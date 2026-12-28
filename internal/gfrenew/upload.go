package gfrenew

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// UploadResult holds the response returned by upload_chunk.php on the final chunk.
type UploadResult struct {
	URL        string `json:"url"`
	DelKey     string `json:"delkey"`
	Filename   string `json:"filename"`
	JWT        string `json:"jwt"`
	Status     int    `json:"status"`
	FinishedAt string `json:"finished_at"`
}

// Uploader performs chunked concurrent uploads replicating gfile/gigafile's protocol,
// preserving the real filename, keeping ordered chunk finalization, and supporting clean cancellation.
type Uploader struct {
	FilePath   string
	UploadName string
	Client     *http.Client
	Lifetime   int
	Server     string
	Workers    int
	ChunkSize  int64
	Log        func(string)
	OnProgress ProgressFunc

	token        string
	mu           sync.Mutex
	cond         *sync.Cond
	currentChunk int
	failed       bool
	firstErr     error
	result       *UploadResult
	totalSent    atomic.Int64
	totalSize    int64
}

func randomHexToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (u *Uploader) logf(msg string) {
	if u.Log != nil {
		u.Log(msg)
	}
}

func (u *Uploader) markFailed(err error) {
	u.mu.Lock()
	if !u.failed {
		u.failed = true
		u.firstErr = err
	}
	u.cond.Broadcast()
	u.mu.Unlock()
}

func (u *Uploader) isFailed() bool {
	u.mu.Lock()
	f := u.failed
	u.mu.Unlock()
	return f
}

func (u *Uploader) buildChunkBody(chunkNo, totalChunks int) ([]byte, string, error) {
	f, err := os.Open(u.FilePath)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()

	start := int64(chunkNo) * u.ChunkSize
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, "", err
	}
	length := u.ChunkSize
	if remaining := u.totalSize - start; remaining < length {
		length = remaining
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fields := [][2]string{
		{"id", u.token},
		{"name", u.UploadName},
		{"chunk", strconv.Itoa(chunkNo)},
		{"chunks", strconv.Itoa(totalChunks)},
		{"lifetime", strconv.Itoa(u.Lifetime)},
	}
	for _, kv := range fields {
		if err := w.WriteField(kv[0], kv[1]); err != nil {
			return nil, "", err
		}
	}

	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", `form-data; name="file"; filename="blob"`)
	partHeader.Set("Content-Type", "application/octet-stream")
	part, err := w.CreatePart(partHeader)
	if err != nil {
		return nil, "", err
	}
	if _, err := io.CopyN(part, f, length); err != nil && !errors.Is(err, io.EOF) {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

type gatedReader struct {
	data      []byte
	offset    int
	chunkNo   int
	ctx       context.Context
	uploader  *Uploader
	counted   int64
}

func (g *gatedReader) Read(p []byte) (int, error) {
	if g.ctx.Err() != nil {
		return 0, g.ctx.Err()
	}
	if g.uploader.isFailed() {
		return 0, errors.New("upload aborted")
	}
	remaining := len(g.data) - g.offset
	if remaining <= 0 {
		return 0, io.EOF
	}
	tick := 128 * 1024
	if len(p) < tick {
		tick = len(p)
	}
	end := g.offset + tick
	if end >= len(g.data) {
		// Hold back the final byte until it is this chunk's turn to finalize.
		// Because net/http wraps req.Body with io.LimitReader(ContentLength),
		// waiting after the last byte is never reached and chunks would race on the server.
		if remaining > 1 {
			end = len(g.data) - 1
		} else {
			g.uploader.mu.Lock()
			for g.chunkNo != g.uploader.currentChunk && !g.uploader.failed {
				if g.ctx.Err() != nil {
					g.uploader.mu.Unlock()
					return 0, g.ctx.Err()
				}
				g.uploader.cond.Wait()
			}
			failed := g.uploader.failed
			ctxErr := g.ctx.Err()
			g.uploader.mu.Unlock()
			if failed {
				return 0, errors.New("upload aborted")
			}
			if ctxErr != nil {
				return 0, ctxErr
			}
			end = len(g.data)
		}
	}
	n := copy(p, g.data[g.offset:end])
	g.offset += n
	g.counted += int64(n)
	cur := g.uploader.totalSent.Add(int64(n))
	if g.uploader.OnProgress != nil {
		label := g.uploader.UploadName
		total := g.uploader.totalSize
		if cur > total {
			cur = total
		}
		g.uploader.OnProgress("upload", label, cur, total)
	}
	return n, nil
}

func (u *Uploader) uploadChunk(ctx context.Context, chunkNo, totalChunks int) error {
	if u.isFailed() || ctx.Err() != nil {
		return ctx.Err()
	}
	body, contentType, err := u.buildChunkBody(chunkNo, totalChunks)
	if err != nil {
		return fmt.Errorf("准备分块 %d/%d 失败: %w", chunkNo+1, totalChunks, err)
	}

	endpoint := fmt.Sprintf("https://%s/upload_chunk.php", u.Server)
	var parsedResp UploadResult

	for attempt := 1; attempt <= MaxChunkRetries; attempt++ {
		if u.isFailed() {
			return u.firstErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		reader := &gatedReader{
			data:     body,
			chunkNo:  chunkNo,
			ctx:      ctx,
			uploader: u,
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, reader)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", contentType)
		req.ContentLength = int64(len(body))

		resp, err := u.Client.Do(req)
		if err == nil {
			respBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
			_ = resp.Body.Close()
			if readErr != nil {
				err = readErr
			} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				err = fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(bytes.TrimSpace(respBytes)))
			} else {
				var raw map[string]any
				if jsonErr := json.Unmarshal(respBytes, &raw); jsonErr != nil {
					err = fmt.Errorf("解析响应 JSON 失败: %w", jsonErr)
				} else if _, hasStatus := raw["status"]; !hasStatus {
					err = fmt.Errorf("响应缺少 status 字段: %s", string(respBytes))
				} else if jsonErr := json.Unmarshal(respBytes, &parsedResp); jsonErr != nil {
					err = fmt.Errorf("解析响应字段失败: %w", jsonErr)
				} else {
					err = nil
				}
			}
		}

		if err == nil {
			break
		}

		// Roll back counted bytes before retrying so progress doesn't inflate beyond total.
		if reader.counted > 0 {
			u.totalSent.Add(-reader.counted)
		}

		if u.isFailed() || ctx.Err() != nil {
			return err
		}
		if attempt >= MaxChunkRetries {
			return fmt.Errorf("chunk %d/%d 连续重试 %d 次失败: %w", chunkNo+1, totalChunks, MaxChunkRetries, err)
		}
		waitSec := 1 << (attempt - 1)
		if waitSec > 10 {
			waitSec = 10
		}
		u.logf(fmt.Sprintf("  chunk %d/%d 出错 (%d/%d): %v，%ds 后重试...",
			chunkNo+1, totalChunks, attempt, MaxChunkRetries, err, waitSec))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(waitSec) * time.Second):
		}
	}

	u.mu.Lock()
	u.currentChunk++
	if parsedResp.URL != "" {
		cp := parsedResp
		u.result = &cp
	}
	if parsedResp.Status != 0 {
		u.failed = true
		u.firstErr = fmt.Errorf("上传出错 (status=%d)", parsedResp.Status)
		u.logf(fmt.Sprintf("  上传出错: status=%d", parsedResp.Status))
	}
	u.cond.Broadcast()
	errOut := u.firstErr
	u.mu.Unlock()

	if parsedResp.Status != 0 {
		return errOut
	}
	return nil
}

// Upload uploads the configured file and returns the resulting UploadResult.
func (u *Uploader) Upload(ctx context.Context) (*UploadResult, error) {
	u.cond = sync.NewCond(&u.mu)
	if u.UploadName == "" {
		u.UploadName = filepath.Base(u.FilePath)
	}
	if u.Workers <= 0 {
		u.Workers = UploadWorkers
	}
	if u.ChunkSize <= 0 {
		u.ChunkSize = UploadChunkSize
	}
	u.token = randomHexToken()

	stat, err := os.Stat(u.FilePath)
	if err != nil {
		return nil, err
	}
	if stat.Size() == 0 {
		return nil, fmt.Errorf("暂不支持上传 0 字节文件: %s", u.UploadName)
	}
	u.totalSize = stat.Size()
	totalChunks := int(math.Ceil(float64(u.totalSize) / float64(u.ChunkSize)))

	u.logf(fmt.Sprintf("  远端文件名: %s", u.UploadName))
	u.logf(fmt.Sprintf("  大小 %s，分块 %s，共 %d 块",
		BytesToSizeStr(u.totalSize), BytesToSizeStr(u.ChunkSize), totalChunks))

	if u.Server == "" {
		cfg := FetchSiteConfig(ctx, u.Client)
		u.Server = cfg.Server
	}
	if u.Server == "" {
		return nil, errors.New("无法从官网获取上传服务器地址")
	}

	uploadCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Wake any goroutines blocked on cond when uploadCtx is cancelled.
	stopWake := context.AfterFunc(uploadCtx, func() {
		u.mu.Lock()
		u.cond.Broadcast()
		u.mu.Unlock()
	})
	defer stopWake()

	// Upload chunk 0 first to establish server cookies cleanly.
	if err := u.uploadChunk(uploadCtx, 0, totalChunks); err != nil {
		return nil, fmt.Errorf("首块上传失败: %w", err)
	}

	if totalChunks > 1 {
		workers := u.Workers
		if totalChunks-1 < workers {
			workers = totalChunks - 1
		}
		jobs := make(chan int, totalChunks-1)
		for i := 1; i < totalChunks; i++ {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for chunkNo := range jobs {
					if u.isFailed() || uploadCtx.Err() != nil {
						return
					}
					if err := u.uploadChunk(uploadCtx, chunkNo, totalChunks); err != nil {
						u.markFailed(err)
						cancel()
						return
					}
				}
			}()
		}
		wg.Wait()
	}

	if uploadCtx.Err() != nil && u.firstErr == nil {
		return nil, uploadCtx.Err()
	}
	if u.failed {
		return nil, u.firstErr
	}
	if u.result == nil || u.result.URL == "" {
		return nil, errors.New("上传失败：未收到有效的返回链接")
	}
	u.result.FinishedAt = time.Now().Format("2006-01-02 15:04:05")
	return u.result, nil
}
