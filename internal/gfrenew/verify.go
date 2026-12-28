package gfrenew

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
)

// VerifyUploadedFile parses the newly created link and checks download.php's Content-Length
// response header against expectedSize without downloading the file body.
func VerifyUploadedFile(ctx context.Context, client *http.Client, uploadedURL string, expectedSize int64, logf func(string)) error {
	files, pageURL, err := ParseDownloadPage(ctx, client, uploadedURL, nil)
	if err != nil || len(files) == 0 {
		return fmt.Errorf("无法解析新链接进行校验 (%s): %w", uploadedURL, err)
	}
	dlURL, err := BuildDownloadURL(pageURL, files[0].FileID, "")
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("校验请求失败 (%s): %w", uploadedURL, err)
	}
	// Close body immediately — we only inspect headers.
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("校验响应 HTTP %d (%s)", resp.StatusCode, uploadedURL)
	}

	var remoteSize int64
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if parsed, parseErr := strconv.ParseInt(cl, 10, 64); parseErr == nil {
			remoteSize = parsed
		}
	}
	if remoteSize != expectedSize {
		return fmt.Errorf("上传校验失败: 期望 %d 字节，远端为 %d 字节", expectedSize, remoteSize)
	}
	if logf != nil {
		logf(fmt.Sprintf("  校验通过 (%s)", BytesToSizeStr(remoteSize)))
	}
	return nil
}
