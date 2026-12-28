//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/LidoCKT/gfile-renew/internal/gfrenew"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// InitPayload is returned to the frontend on startup.
type InitPayload struct {
	Version        string                 `json:"version"`
	Settings       gfrenew.Settings       `json:"settings"`
	Lifetimes      []int                  `json:"lifetimes"`
	LifetimesLive  bool                   `json:"lifetimes_live"`
	History        []gfrenew.HistoryEntry `json:"history"`
	ClipboardURL   string                 `json:"clipboard_url"`
	DefaultTempDir string                 `json:"default_temp_dir"`
}

// LifetimesPayload represents refreshed website retention options.
type LifetimesPayload struct {
	Lifetimes     []int `json:"lifetimes"`
	LifetimesLive bool  `json:"lifetimes_live"`
}

// RenewRequest carries user input for starting a renewal job from the UI.
type RenewRequest struct {
	URL       string `json:"url"`
	Key       string `json:"key"`
	Lifetime  int    `json:"lifetime"`
	MultiMode string `json:"multi_mode"`
	Proxy     string `json:"proxy"`
	Timeout   int    `json:"timeout"`
	Verify    bool   `json:"verify"`
	KeepTemp  bool   `json:"keep_temp"`
	TempDir   string `json:"temp_dir"`
}

// App binds backend methods for the Wails WebView2 GUI.
type App struct {
	ctx      context.Context
	version  string
	mu       sync.Mutex
	running  bool
	cancelFn context.CancelFunc
}

func NewApp(ver string) *App {
	return &App{version: ver}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) shutdown(ctx context.Context) {
	a.CancelRenew()
}

func (a *App) defaultTempBase() string {
	exe, err := os.Executable()
	if err == nil {
		return filepath.Join(filepath.Dir(exe), gfrenew.TempDirName)
	}
	return gfrenew.TempDirName
}

// Init loads persisted settings, history, clipboard URL hint, and fallback lifetimes immediately.
func (a *App) Init() InitPayload {
	settings := gfrenew.LoadSettings()
	clipURL := ""
	if settings.AutoClipboard {
		clipURL = a.GetClipboardURL()
	}
	return InitPayload{
		Version:        a.version,
		Settings:       settings,
		Lifetimes:      append([]int(nil), gfrenew.FallbackLifetimes...),
		LifetimesLive:  false,
		History:        gfrenew.LoadHistory(),
		ClipboardURL:   clipURL,
		DefaultTempDir: a.defaultTempBase(),
	}
}

// RefreshLifetimes queries gigafile.nu (fallback .jp) gf_meter.js for currently allowed retention days.
func (a *App) RefreshLifetimes(rawProxy string) LifetimesPayload {
	values, live := gfrenew.FetchLifetimesForHelp(strings.TrimSpace(rawProxy))
	return LifetimesPayload{
		Lifetimes:     values,
		LifetimesLive: live,
	}
}

// GetClipboardURL returns a valid gigafile URL from clipboard, or empty string.
func (a *App) GetClipboardURL() string {
	if a.ctx == nil {
		return ""
	}
	text, err := runtime.ClipboardGetText(a.ctx)
	if err != nil {
		return ""
	}
	text = strings.TrimSpace(text)
	if gfrenew.URLPattern.MatchString(text) {
		return text
	}
	return ""
}

// CopyText copies text to the Windows clipboard.
func (a *App) CopyText(text string) error {
	if a.ctx == nil {
		return fmt.Errorf("应用尚未初始化")
	}
	return runtime.ClipboardSetText(a.ctx, text)
}

// PickTempDir opens a native Windows directory chooser for the temporary download folder.
func (a *App) PickTempDir() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未初始化")
	}
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择临时下载目录",
	})
}

// SaveSettings persists user preferences to config.json.
func (a *App) SaveSettings(s gfrenew.Settings) error {
	return gfrenew.SaveSettings(s)
}

// GetHistory returns stored renewal history entries.
func (a *App) GetHistory() []gfrenew.HistoryEntry {
	return gfrenew.LoadHistory()
}

// ClearHistory deletes all stored renewal history entries.
func (a *App) ClearHistory() error {
	return gfrenew.ClearHistory()
}

// AdjustWindowHeight grows or shrinks the window height by delta logical pixels,
// clamped between min height and the current display height minus taskbar margin.
// It returns true when the height hit the monitor cap so the UI can enable scrolling.
func (a *App) AdjustWindowHeight(delta int) bool {
	if a.ctx == nil {
		return false
	}
	w, h := runtime.WindowGetSize(a.ctx)
	if w <= 0 || h <= 0 {
		return false
	}
	maxH := 980
	screenH := 0
	if screens, err := runtime.ScreenGetAll(a.ctx); err == nil && len(screens) > 0 {
		screenH = screens[0].Size.Height
		for _, s := range screens {
			if s.IsCurrent && s.Size.Height > 0 {
				screenH = s.Size.Height
				break
			}
		}
		if screenH > 200 {
			maxH = screenH - 44
		}
	}
	minH := 460
	targetH := h + delta
	clamped := false
	if targetH < minH {
		targetH = minH
	}
	if targetH >= maxH {
		clamped = targetH > maxH
		targetH = maxH
	}
	if targetH != h {
		runtime.WindowSetSize(a.ctx, w, targetH)
		if screenH > 200 && targetH > h {
			x, y := runtime.WindowGetPosition(a.ctx)
			maxBottom := screenH - 44
			if y+targetH > maxBottom {
				newY := maxBottom - targetH
				if newY < 0 {
					newY = 0
				}
				if newY != y {
					runtime.WindowSetPosition(a.ctx, x, newY)
				}
			}
		}
	}
	return clamped
}

// CancelRenew stops an active renewal job if one is running.
func (a *App) CancelRenew() {
	a.mu.Lock()
	cancel := a.cancelFn
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (a *App) emit(event string, data any) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, event, data)
	}
}

func (a *App) emitLog(msg string) {
	ts := time.Now().Format("15:04:05")
	cleaned := strings.TrimLeft(msg, "\r\n")
	if cleaned == "" {
		return
	}
	a.emit("renew:log", fmt.Sprintf("[%s] %s", ts, cleaned))
}

// StartRenew validates inputs, launches renewal asynchronously, and streams events to the frontend.
func (a *App) StartRenew(req RenewRequest) error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return fmt.Errorf("当前已有任务正在运行")
	}
	targetURL := strings.TrimSpace(req.URL)
	if !gfrenew.URLPattern.MatchString(targetURL) {
		a.mu.Unlock()
		return fmt.Errorf("请输入有效的 gigafile.nu 或 gigafile.jp 下载链接")
	}
	proxyURL, err := gfrenew.NormalizeProxyURL(req.Proxy)
	if err != nil {
		a.mu.Unlock()
		return err
	}
	timeoutSec := req.Timeout
	if timeoutSec <= 0 {
		timeoutSec = gfrenew.DefaultTimeout
	}
	multiMode := req.MultiMode
	if multiMode != "separate" {
		multiMode = "matomete"
	}

	client, err := gfrenew.NewHTTPClient(proxyURL, time.Duration(timeoutSec)*time.Second)
	if err != nil {
		a.mu.Unlock()
		return fmt.Errorf("初始化网络客户端失败: %w", err)
	}

	// Persist proxy/options when remember_proxy is enabled.
	s := gfrenew.LoadSettings()
	if s.RememberProxy {
		s.Proxy = strings.TrimSpace(req.Proxy)
	} else {
		s.Proxy = ""
	}
	s.Timeout = timeoutSec
	s.DefaultMultiMode = multiMode
	s.Verify = req.Verify
	s.KeepTemp = req.KeepTemp
	s.TempDir = strings.TrimSpace(req.TempDir)
	_ = gfrenew.SaveSettings(s)

	ctx, cancel := context.WithCancel(a.ctx)
	a.running = true
	a.cancelFn = cancel
	a.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			a.mu.Lock()
			a.running = false
			a.cancelFn = nil
			a.mu.Unlock()
		}()

		a.emitLog("开始续期: " + targetURL)
		if proxyURL != "" {
			a.emitLog("使用代理: " + proxyURL)
		}

		a.emit("renew:status", map[string]any{"label": "正在获取官网配置...", "percent": 0, "speed": ""})
		cfg := gfrenew.FetchSiteConfig(ctx, client)
		a.emit("renew:lifetimes", LifetimesPayload{
			Lifetimes:     cfg.Lifetimes,
			LifetimesLive: cfg.LifetimesLive,
		})

		chosenLifetime := req.Lifetime
		if chosenLifetime <= 0 || !gfrenew.ContainsInt(cfg.Lifetimes, chosenLifetime) {
			chosenLifetime = gfrenew.MaxInt(cfg.Lifetimes)
		}
		src := "实时获取"
		if !cfg.LifetimesLive {
			src = "兜底参考"
		}
		a.emitLog(fmt.Sprintf("官网配置: server=%s, 支持期限=%s 天 (%s), 本次使用=%d 天",
			cfg.Server, gfrenew.FormatLifetimes(cfg.Lifetimes), src, chosenLifetime))

		a.emit("renew:status", map[string]any{"label": "正在解析原链接...", "percent": 0, "speed": ""})
		files, finalPageURL, err := gfrenew.ParseDownloadPage(ctx, client, targetURL, a.emitLog)
		if err != nil {
			a.emitLog("ERROR: " + err.Error())
			a.emit("renew:error", map[string]any{"message": err.Error(), "cancelled": ctx.Err() != nil})
			return
		}

		fileRows := make([]map[string]any, len(files))
		for i, f := range files {
			fileRows[i] = map[string]any{
				"index":  i,
				"name":   f.Name,
				"size":   f.SizeStr,
				"state":  "pending",
				"detail": "等待中",
			}
		}
		a.emit("renew:files", fileRows)
		a.emitLog(fmt.Sprintf("解析成功: 找到 %d 个文件", len(files)))

		var (
			lastKey   string
			lastBytes int64
			lastAt    time.Time
			speedText string
		)
		onProgress := func(phase, label string, cur, total int64) {
			now := time.Now()
			key := phase + "|" + label
			done := total > 0 && cur >= total
			if key == lastKey && !done && now.Sub(lastAt) < 120*time.Millisecond {
				return
			}
			if key == lastKey && !lastAt.IsZero() {
				dt := now.Sub(lastAt).Seconds()
				if dt >= 0.12 && cur >= lastBytes {
					bps := float64(cur-lastBytes) / dt
					speedText = gfrenew.BytesToSizeStr(int64(bps)) + "/s"
				}
			} else {
				speedText = ""
			}
			lastKey = key
			lastBytes = cur
			lastAt = now

			pct := 0.0
			if total > 0 {
				pct = float64(cur) / float64(total) * 100
				if pct > 100 {
					pct = 100
				}
			}
			prefix := "下载中"
			if phase == "upload" {
				prefix = "上传中 (4 并发)"
			}
			a.emit("renew:status", map[string]any{
				"label":   fmt.Sprintf("%s: %s", prefix, label),
				"percent": pct,
				"speed":   speedText,
				"current": gfrenew.BytesToSizeStr(cur),
				"total":   gfrenew.BytesToSizeStr(total),
			})
		}

		results, _, err := gfrenew.Renew(ctx, gfrenew.Options{
			Client:    client,
			Files:     files,
			PageURL:   finalPageURL,
			Key:       req.Key,
			Lifetime:  chosenLifetime,
			MultiMode: multiMode,
			Server:    cfg.Server,
			Verify:    req.Verify,
			KeepTemp:  req.KeepTemp,
			TempBase:  strings.TrimSpace(req.TempDir),
			Log:       a.emitLog,
			OnProgress: onProgress,
			OnFileState: func(idx int, name, state, detail string) {
				a.emit("renew:file_state", map[string]any{
					"index":  idx,
					"name":   name,
					"state":  state,
					"detail": detail,
				})
			},
		})
		if err != nil {
			a.emitLog("ERROR: " + err.Error())
			a.emit("renew:error", map[string]any{
				"message":   err.Error(),
				"cancelled": ctx.Err() != nil,
			})
			return
		}

		entry := gfrenew.HistoryEntry{
			ID:          fmt.Sprintf("%d", time.Now().UnixNano()),
			CreatedAt:   time.Now().Format("2006-01-02 15:04"),
			OriginalURL: targetURL,
			Lifetime:    chosenLifetime,
			MultiMode:   multiMode,
			Items:       results,
		}
		_ = gfrenew.AppendHistory(entry)

		a.emit("renew:done", map[string]any{
			"results":  results,
			"lifetime": chosenLifetime,
			"verified": req.Verify,
			"history":  gfrenew.LoadHistory(),
		})
	}()

	return nil
}
