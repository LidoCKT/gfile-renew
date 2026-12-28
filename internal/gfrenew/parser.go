package gfrenew

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

var (
	reDownloadOnclick = regexp.MustCompile(`download\(\d+,\s*'(.+?)'`)
	reMatometeSize    = regexp.MustCompile(`（(.+?)）`)
)

// FileInfo describes one downloadable entry parsed from a gigafile page.
type FileInfo struct {
	Name    string
	SizeStr string
	FileID  string
}

// BuildDownloadURL constructs download.php using the final redirected pageURL's origin.
func BuildDownloadURL(pageURL, fileID, key string) (string, error) {
	u, err := url.Parse(pageURL)
	if err != nil {
		return "", fmt.Errorf("无效的页面 URL %q: %w", pageURL, err)
	}
	q := url.Values{}
	q.Set("file", fileID)
	if key != "" {
		q.Set("dlkey", key)
	}
	return fmt.Sprintf("%s://%s/download.php?%s", u.Scheme, u.Host, q.Encode()), nil
}

func fetchRealFilename(ctx context.Context, client *http.Client, pageURL, fileID, fallback string, logf func(string)) string {
	u, err := url.Parse(pageURL)
	if err != nil {
		return fallback
	}
	hostname := u.Hostname()
	dot := strings.IndexByte(hostname, '.')
	if dot <= 0 || dot >= len(hostname)-1 {
		return fallback
	}
	serverID := hostname[:dot]
	domain := hostname[dot+1:]
	api := fmt.Sprintf("https://%sx.%s/get_uploaded_file_name_jx.php?file=%s&_=%d",
		serverID, domain, url.QueryEscape(fileID), time.Now().UnixMilli())

	resp, err := doGetWithRetry(ctx, client, api, 2)
	if err != nil {
		if logf != nil {
			logf(fmt.Sprintf("  警告: 查询真实文件名失败 (%s): %v", fileID, err))
		}
		return fallback
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fallback
	}
	var payload struct {
		Filename string `json:"filename"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return fallback
	}
	if payload.Filename != "" {
		return payload.Filename
	}
	return fallback
}

// ParseDownloadPage fetches and parses a single-file or matomete download page.
// It preserves the original domain and returns the final redirected URL (resp.Request.URL)
// so subsequent API lookups and downloads stay within the exact same host and cookie scope.
func ParseDownloadPage(ctx context.Context, client *http.Client, rawURL string, logf func(string)) ([]FileInfo, string, error) {
	trimmed := strings.TrimSpace(rawURL)
	m := URLPattern.FindStringSubmatch(trimmed)
	if len(m) < 2 {
		return nil, "", fmt.Errorf("无效的 URL: %s", rawURL)
	}
	rootFileID := m[1]

	resp, err := doGetWithRetry(ctx, client, trimmed, MaxRequestRetries)
	if err != nil {
		return nil, "", fmt.Errorf("请求下载页失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("下载页返回 HTTP %d", resp.StatusCode)
	}
	finalURL := trimmed
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, "", fmt.Errorf("读取下载页失败: %w", err)
	}
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, "", fmt.Errorf("解析下载页 HTML 失败: %w", err)
	}

	var files []FileInfo
	if findByID(doc, "contents_matomete") != nil {
		for _, ele := range findAllByClass(doc, "matomete_file") {
			infoBox := findByClass(ele, "matomete_file_info")
			if infoBox == nil {
				continue
			}
			spans := directChildElems(infoBox)
			if len(spans) < 3 {
				return nil, "", fmt.Errorf("无法解析 matomete 文件信息节点 (%s)", finalURL)
			}
			webName := strings.TrimSpace(nodeText(spans[1]))
			sizeText := strings.TrimSpace(nodeText(spans[2]))
			sizeMatch := reMatometeSize.FindStringSubmatch(sizeText)
			if len(sizeMatch) < 2 {
				return nil, "", fmt.Errorf("无法解析 matomete 文件大小: %q", sizeText)
			}
			btn := findByClass(ele, "download_panel_btn_dl")
			if btn == nil {
				return nil, "", fmt.Errorf("无法找到下载按钮节点 (%s)", finalURL)
			}
			onclick := getAttr(btn, "onclick")
			fidMatch := reDownloadOnclick.FindStringSubmatch(onclick)
			if len(fidMatch) < 2 {
				return nil, "", fmt.Errorf("无法从 onclick 提取 file_id: %q", onclick)
			}
			fid := fidMatch[1]
			if strings.Contains(webName, "*") {
				webName = fetchRealFilename(ctx, client, finalURL, fid, webName, logf)
			}
			files = append(files, FileInfo{
				Name:    webName,
				SizeStr: sizeMatch[1],
				FileID:  fid,
			})
		}
	} else {
		sizeEl := findByClass(doc, "dl_size")
		nameEl := findByID(doc, "dl")
		if sizeEl == nil || nameEl == nil {
			return nil, "", fmt.Errorf("无法解析页面(可能已过期或被删除): %s", finalURL)
		}
		webName := strings.TrimSpace(nodeText(nameEl))
		sizeStr := strings.TrimSpace(nodeText(sizeEl))
		if strings.Contains(webName, "*") {
			webName = fetchRealFilename(ctx, client, finalURL, rootFileID, webName, logf)
		}
		files = append(files, FileInfo{
			Name:    webName,
			SizeStr: sizeStr,
			FileID:  rootFileID,
		})
	}

	if len(files) == 0 {
		return nil, "", fmt.Errorf("页面中未找到任何文件: %s", finalURL)
	}
	return files, finalURL, nil
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, class string) bool {
	if n.Type != html.ElementNode {
		return false
	}
	for _, c := range strings.Fields(getAttr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

func findByID(root *html.Node, id string) *html.Node {
	var found *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != nil {
			return
		}
		if n.Type == html.ElementNode && getAttr(n, "id") == id {
			found = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
}

func findByClass(root *html.Node, class string) *html.Node {
	var found *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found != nil {
			return
		}
		if hasClass(n, class) {
			found = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
}

func findAllByClass(root *html.Node, class string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if hasClass(n, class) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func directChildElems(parent *html.Node) []*html.Node {
	var out []*html.Node
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
