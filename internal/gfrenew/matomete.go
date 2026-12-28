package gfrenew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// MatometeResult holds the bundled single-link response from matomete_get_url.php.
type MatometeResult struct {
	URL    string `json:"url"`
	DelKey string `json:"delkey"`
	Status int    `json:"status"`
}

// CreateMatomete bundles multiple uploaded file links into a single matomete URL.
func CreateMatomete(ctx context.Context, client *http.Client, server string, urls, delKeys []string, lifetime int) (*MatometeResult, error) {
	if server == "" {
		cfg := FetchSiteConfig(ctx, client)
		server = cfg.Server
	}
	if server == "" {
		return nil, errors.New("无法从官网获取打包服务器地址")
	}

	form := url.Values{}
	for _, u := range urls {
		form.Add("urls[]", u)
	}
	for _, dk := range delKeys {
		form.Add("dlkeys[]", dk)
	}
	form.Set("file_name", "")
	form.Set("dlkey", "")
	form.Set("lifetime", strconv.Itoa(lifetime))

	endpoint := fmt.Sprintf("https://%s/matomete_get_url.php", server)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("创建まとめ请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return nil, fmt.Errorf("读取まとめ响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("创建まとめ返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var res MatometeResult
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("解析まとめ响应失败: %w", err)
	}
	if res.Status != 0 || res.URL == "" {
		return nil, fmt.Errorf("创建まとめ失败: %s", strings.TrimSpace(string(body)))
	}
	return &res, nil
}
