package gfrenew

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	reCDUTF8     = regexp.MustCompile(`(?i)filename\*=UTF-8''([^;]+)`)
	reCDQuoted   = regexp.MustCompile(`(?i)filename="([^"]+)"`)
	reCDUnquoted = regexp.MustCompile(`(?i)filename=([^\s;]+)`)
)

// ParseContentDispositionFilename extracts a filename from Content-Disposition,
// preferring RFC 5987 filename*=UTF-8''... over plain filename.
func ParseContentDispositionFilename(cdHeader string) string {
	if cdHeader == "" {
		return ""
	}
	if m := reCDUTF8.FindStringSubmatch(cdHeader); len(m) >= 2 {
		if decoded, err := url.QueryUnescape(strings.TrimSpace(m[1])); err == nil && decoded != "" {
			return decoded
		}
		if decoded, err := url.PathUnescape(strings.TrimSpace(m[1])); err == nil && decoded != "" {
			return decoded
		}
	}
	if m := reCDQuoted.FindStringSubmatch(cdHeader); len(m) >= 2 {
		return m[1]
	}
	if m := reCDUnquoted.FindStringSubmatch(cdHeader); len(m) >= 2 {
		return m[1]
	}
	return ""
}

// ProgressFunc reports byte progress for download or upload operations.
type ProgressFunc func(phase, label string, current, total int64)

// ProbeRemoteFile reads only download.php response headers to obtain the real filename and byte size.
func ProbeRemoteFile(ctx context.Context, client *http.Client, pageURL, fileID, key, fallbackName string) (string, int64, error) {
	dlURL, err := BuildDownloadURL(pageURL, fileID, key)
	if err != nil {
		return "", -1, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", -1, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", -1, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", -1, fmt.Errorf("探测返回 HTTP %d", resp.StatusCode)
	}
	realName := ParseContentDispositionFilename(resp.Header.Get("Content-Disposition"))
	if realName == "" {
		realName = fallbackName
	}
	var expectedSize int64 = -1
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if parsed, parseErr := strconv.ParseInt(cl, 10, 64); parseErr == nil && parsed >= 0 {
			expectedSize = parsed
		}
	}
	return realName, expectedSize, nil
}

// DownloadOneFile streams one file from download.php (derived from final pageURL) into destPath.
// It returns the real filename extracted from Content-Disposition (or fallback name).
func DownloadOneFile(
	ctx context.Context,
	client *http.Client,
	pageURL, fileID, key, destPath, fallbackName string,
	onProgress ProgressFunc,
) (string, int64, error) {
	dlURL, err := BuildDownloadURL(pageURL, fileID, key)
	if err != nil {
		return "", 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("下载请求失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, fmt.Errorf("下载返回 HTTP %d", resp.StatusCode)
	}

	realName := ParseContentDispositionFilename(resp.Header.Get("Content-Disposition"))
	if realName == "" {
		realName = fallbackName
	}
	if realName == "" {
		realName = filepath.Base(destPath)
	}

	var expectedSize int64 = -1
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if parsed, err := strconv.ParseInt(cl, 10, 64); err == nil && parsed >= 0 {
			expectedSize = parsed
		}
	}

	tempPath := destPath + ".dl"
	f, err := os.Create(tempPath)
	if err != nil {
		return "", 0, fmt.Errorf("创建临时文件失败: %w", err)
	}

	cleanupTemp := func() {
		_ = f.Close()
		_ = os.Remove(tempPath)
	}

	buf := make([]byte, ChunkCopySize)
	var written int64
	for {
		if ctx.Err() != nil {
			cleanupTemp()
			return "", 0, ctx.Err()
		}
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			wn, writeErr := f.Write(buf[:n])
			if writeErr != nil {
				cleanupTemp()
				return "", 0, fmt.Errorf("写入临时文件失败: %w", writeErr)
			}
			written += int64(wn)
			if onProgress != nil {
				onProgress("download", realName, written, expectedSize)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanupTemp()
			return "", 0, fmt.Errorf("读取下载流失败: %w", readErr)
		}
	}

	if err := f.Close(); err != nil {
		_ = os.Remove(tempPath)
		return "", 0, fmt.Errorf("关闭临时文件失败: %w", err)
	}

	if expectedSize >= 0 && written != expectedSize {
		_ = os.Remove(tempPath)
		return "", 0, fmt.Errorf("下载不完整: 期望 %d 字节，实际 %d 字节", expectedSize, written)
	}

	if err := os.Rename(tempPath, destPath); err != nil {
		_ = os.Remove(tempPath)
		return "", 0, fmt.Errorf("移动临时文件失败: %w", err)
	}

	return realName, written, nil
}
