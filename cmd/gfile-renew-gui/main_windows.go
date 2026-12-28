//go:build windows

package main

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/LidoCKT/gfile-renew/internal/gfrenew"
	"golang.org/x/sys/windows"
)

const (
	wsOverlapped   = 0x00000000
	wsCaption      = 0x00C00000
	wsSysMenu      = 0x00080000
	wsMinimizeBox  = 0x00020000
	wsVisible      = 0x10000000
	wsChild        = 0x40000000
	wsTabStop      = 0x00010000
	wsVScroll      = 0x00200000
	wsBorder       = 0x00800000
	wsExClientEdge = 0x00000200

	esAutoHScroll = 0x0080
	esAutoVScroll = 0x0040
	esMultiLine   = 0x0004
	esReadOnly    = 0x0800
	esNumber      = 0x2000

	bsPushButton    = 0x0000
	bsDefPushButton = 0x0001
	bsAutoCheckBox  = 0x0003

	cbsDropDownList = 0x0003

	ssLeft = 0x0000

	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmSetFont        = 0x0030
	wmCommand        = 0x0111
	wmCtlColorStatic = 0x0138
	wmApp            = 0x8000
	wmAppDispatch    = wmApp + 1

	emSetSel       = 0x00B1
	emReplaceSel   = 0x00C2
	emSetCueBanner = 0x1501

	bmGetCheck = 0x00F0
	bmSetCheck = 0x00F1
	bstChecked = 1

	cbAddString    = 0x0143
	cbResetContent = 0x014B
	cbGetCurSel    = 0x0147
	cbSetCurSel    = 0x014E

	pbmSetRange32 = 0x0406
	pbmSetPos     = 0x0402

	swShow      = 5
	colorBtnFace = 15
	idcArrow    = 32512
	fwNormal    = 400
	fwSemiBold  = 600
	defaultCharset = 1
	logPixelSY  = 90

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	iccProgressClass   = 0x00000020
	iccStandardClasses = 0x00004000

	idStart    = 101
	idCancel   = 102
	idCopy     = 103
	idRefresh  = 104
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	comctl32 = windows.NewLazySystemDLL("comctl32.dll")

	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procShowWindow            = user32.NewProc("ShowWindow")
	procUpdateWindow          = user32.NewProc("UpdateWindow")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procIsDialogMessageW      = user32.NewProc("IsDialogMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procSendMessageW          = user32.NewProc("SendMessageW")
	procSetWindowTextW        = user32.NewProc("SetWindowTextW")
	procGetWindowTextW        = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW  = user32.NewProc("GetWindowTextLengthW")
	procEnableWindow          = user32.NewProc("EnableWindow")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procMessageBoxW           = user32.NewProc("MessageBoxW")
	procGetSysColorBrush      = user32.NewProc("GetSysColorBrush")
	procGetDC                 = user32.NewProc("GetDC")
	procReleaseDC             = user32.NewProc("ReleaseDC")
	procGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	procOpenClipboard         = user32.NewProc("OpenClipboard")
	procCloseClipboard        = user32.NewProc("CloseClipboard")
	procEmptyClipboard        = user32.NewProc("EmptyClipboard")
	procSetClipboardData      = user32.NewProc("SetClipboardData")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procSetProcessDPIAware    = user32.NewProc("SetProcessDPIAware")

	procGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory    = kernel32.NewProc("RtlMoveMemory")

	procCreateFontW = gdi32.NewProc("CreateFontW")
	procGetDeviceCaps = gdi32.NewProc("GetDeviceCaps")
	procSetBkMode   = gdi32.NewProc("SetBkMode")
	procDeleteObject = gdi32.NewProc("DeleteObject")

	procInitCommonControlsEx = comctl32.NewProc("InitCommonControlsEx")
)

type wndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type point struct {
	X, Y int32
}

type msg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type initCommonControlsEx struct {
	Size uint32
	ICC  uint32
}

type appState struct {
	hwnd windows.Handle
	dpi  int

	fontBody  windows.Handle
	fontTitle windows.Handle
	fontMono  windows.Handle
	bgBrush   windows.Handle

	editURL        windows.Handle
	editKey        windows.Handle
	comboLifetime  windows.Handle
	labelLifetime  windows.Handle
	comboMulti     windows.Handle
	editProxy      windows.Handle
	editTimeout    windows.Handle
	chkVerify      windows.Handle
	chkKeepTemp    windows.Handle
	btnStart       windows.Handle
	btnCancel      windows.Handle
	btnCopy        windows.Handle
	btnRefresh     windows.Handle
	progressBar    windows.Handle
	labelStatus    windows.Handle
	editResult     windows.Handle
	editLog        windows.Handle

	lifetimes  []int
	server     string
	lastResult string
	running    bool
	cancelFn   context.CancelFunc

	uiMu    sync.Mutex
	uiQueue []func()
}

var app *appState

func (a *appState) sc(px int) int {
	return px * a.dpi / 96
}

func utf16Ptr(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return nil
	}
	return p
}

func sendMsg(h windows.Handle, m uint32, wp, lp uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(uintptr(h), uintptr(m), wp, lp)
	return r
}

func getText(h windows.Handle) string {
	length, _, _ := procGetWindowTextLengthW.Call(uintptr(h))
	if length == 0 {
		return ""
	}
	buf := make([]uint16, length+1)
	procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), length+1)
	return windows.UTF16ToString(buf)
}

func setText(h windows.Handle, s string) {
	procSetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(utf16Ptr(s))))
}

func enable(h windows.Handle, on bool) {
	var v uintptr
	if on {
		v = 1
	}
	procEnableWindow.Call(uintptr(h), v)
}

func (a *appState) postUI(fn func()) {
	a.uiMu.Lock()
	a.uiQueue = append(a.uiQueue, fn)
	a.uiMu.Unlock()
	procPostMessageW.Call(uintptr(a.hwnd), wmAppDispatch, 0, 0)
}

func (a *appState) flushUI() {
	for {
		a.uiMu.Lock()
		if len(a.uiQueue) == 0 {
			a.uiMu.Unlock()
			return
		}
		fn := a.uiQueue[0]
		a.uiQueue = a.uiQueue[1:]
		a.uiMu.Unlock()
		fn()
	}
}

func (a *appState) appendLog(line string) {
	if !strings.HasSuffix(line, "\r\n") {
		line = strings.ReplaceAll(strings.ReplaceAll(line, "\r\n", "\n"), "\n", "\r\n") + "\r\n"
	}
	curLen := sendMsg(a.editLog, 0x000E, 0, 0) // WM_GETTEXTLENGTH
	sendMsg(a.editLog, emSetSel, curLen, curLen)
	sendMsg(a.editLog, emReplaceSel, 0, uintptr(unsafe.Pointer(utf16Ptr(line))))
}

func (a *appState) setStatus(text string) {
	setText(a.labelStatus, text)
}

func (a *appState) setProgress(cur, total int64) {
	if total <= 0 {
		return
	}
	pos := int(float64(cur) / float64(total) * 1000)
	if pos < 0 {
		pos = 0
	}
	if pos > 1000 {
		pos = 1000
	}
	sendMsg(a.progressBar, pbmSetPos, uintptr(pos), 0)
}

func (a *appState) setLifetimes(values []int, live bool) {
	a.lifetimes = append([]int(nil), values...)
	sendMsg(a.comboLifetime, cbResetContent, 0, 0)
	for _, v := range values {
		sendMsg(a.comboLifetime, cbAddString, 0, uintptr(unsafe.Pointer(utf16Ptr(fmt.Sprintf("%d 天", v)))))
	}
	if len(values) > 0 {
		sendMsg(a.comboLifetime, cbSetCurSel, uintptr(len(values)-1), 0)
	}
	if live {
		setText(a.labelLifetime, "（实时）")
	} else {
		setText(a.labelLifetime, "（兜底）")
	}
}

func (a *appState) createCtrl(exStyle uint32, className, text string, style uint32, x, y, w, h int, id uintptr, font windows.Handle) windows.Handle {
	r, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(utf16Ptr(className))),
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(style|wsChild|wsVisible),
		uintptr(a.sc(x)),
		uintptr(a.sc(y)),
		uintptr(a.sc(w)),
		uintptr(a.sc(h)),
		uintptr(a.hwnd),
		id,
		0,
		0,
	)
	hwnd := windows.Handle(r)
	if font != 0 {
		sendMsg(hwnd, wmSetFont, uintptr(font), 1)
	}
	return hwnd
}

func createFont(dpi, ptSize, weight int, face string) windows.Handle {
	height := -int32(ptSize * dpi / 72)
	r, _, _ := procCreateFontW.Call(
		uintptr(height), 0, 0, 0,
		uintptr(weight),
		0, 0, 0,
		defaultCharset,
		0, 0, 0, 0,
		uintptr(unsafe.Pointer(utf16Ptr(face))),
	)
	return windows.Handle(r)
}

func copyToClipboard(hwnd windows.Handle, text string) bool {
	u16, err := windows.UTF16FromString(text)
	if err != nil {
		return false
	}
	sizeBytes := uintptr(len(u16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, sizeBytes)
	if hMem == 0 {
		return false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return false
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&u16[0])), sizeBytes)
	procGlobalUnlock.Call(hMem)

	ok, _, _ := procOpenClipboard.Call(uintptr(hwnd))
	if ok == 0 {
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	r, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem)
	return r != 0
}

func (a *appState) showError(title, msgText string) {
	procMessageBoxW.Call(
		uintptr(a.hwnd),
		uintptr(unsafe.Pointer(utf16Ptr(msgText))),
		uintptr(unsafe.Pointer(utf16Ptr(title))),
		0x10, // MB_ICONERROR
	)
}

func (a *appState) buildControls() {
	a.fontTitle = createFont(a.dpi, 13, fwSemiBold, "Segoe UI")
	a.fontBody = createFont(a.dpi, 9, fwNormal, "Segoe UI")
	a.fontMono = createFont(a.dpi, 9, fwNormal, "Consolas")

	// Header
	a.createCtrl(0, "STATIC", "GFile-Renew  —  GigaFile 链接续期工具", ssLeft, 18, 12, 600, 26, 0, a.fontTitle)

	// URL row
	a.createCtrl(0, "STATIC", "原链接:", ssLeft, 18, 48, 72, 22, 0, a.fontBody)
	a.editURL = a.createCtrl(wsExClientEdge, "EDIT", "", esAutoHScroll|wsTabStop, 95, 44, 527, 25, 0, a.fontBody)
	sendMsg(a.editURL, emSetCueBanner, 1, uintptr(unsafe.Pointer(utf16Ptr("https://43.gigafile.nu/0728-..."))))

	// Password & Lifetime row
	a.createCtrl(0, "STATIC", "密码(可选):", ssLeft, 18, 82, 72, 22, 0, a.fontBody)
	a.editKey = a.createCtrl(wsExClientEdge, "EDIT", "", esAutoHScroll|wsTabStop, 95, 78, 150, 25, 0, a.fontBody)

	a.createCtrl(0, "STATIC", "保存期限:", ssLeft, 264, 82, 64, 22, 0, a.fontBody)
	a.comboLifetime = a.createCtrl(0, "COMBOBOX", "", cbsDropDownList|wsVScroll|wsTabStop, 330, 78, 92, 180, 0, a.fontBody)
	a.labelLifetime = a.createCtrl(0, "STATIC", "（加载中）", ssLeft, 428, 82, 76, 22, 0, a.fontBody)
	a.btnRefresh = a.createCtrl(0, "BUTTON", "刷新期限", bsPushButton|wsTabStop, 512, 77, 110, 26, idRefresh, a.fontBody)

	// Multi-file & Timeout row
	a.createCtrl(0, "STATIC", "多文件:", ssLeft, 18, 116, 72, 22, 0, a.fontBody)
	a.comboMulti = a.createCtrl(0, "COMBOBOX", "", cbsDropDownList|wsVScroll|wsTabStop, 95, 112, 220, 120, 0, a.fontBody)
	sendMsg(a.comboMulti, cbAddString, 0, uintptr(unsafe.Pointer(utf16Ptr("打包成单链接 (matomete)"))))
	sendMsg(a.comboMulti, cbAddString, 0, uintptr(unsafe.Pointer(utf16Ptr("各自独立链接 (separate)"))))
	sendMsg(a.comboMulti, cbSetCurSel, 0, 0)

	a.createCtrl(0, "STATIC", "超时(秒):", ssLeft, 334, 116, 64, 22, 0, a.fontBody)
	a.editTimeout = a.createCtrl(wsExClientEdge, "EDIT", strconv.Itoa(gfrenew.DefaultTimeout), esNumber|wsTabStop, 400, 112, 60, 25, 0, a.fontBody)

	a.chkVerify = a.createCtrl(0, "BUTTON", "上传后校验", bsAutoCheckBox|wsTabStop, 474, 114, 78, 22, 0, a.fontBody)
	sendMsg(a.chkVerify, bmSetCheck, bstChecked, 0)
	a.chkKeepTemp = a.createCtrl(0, "BUTTON", "保留临时文件", bsAutoCheckBox|wsTabStop, 554, 114, 86, 22, 0, a.fontBody)

	// Proxy row
	a.createCtrl(0, "STATIC", "代理(可选):", ssLeft, 18, 150, 72, 22, 0, a.fontBody)
	a.editProxy = a.createCtrl(wsExClientEdge, "EDIT", "", esAutoHScroll|wsTabStop, 95, 146, 527, 25, 0, a.fontBody)
	sendMsg(a.editProxy, emSetCueBanner, 1, uintptr(unsafe.Pointer(utf16Ptr("socks5h://127.0.0.1:1080  （支持 socks5h/socks5/socks4/http/https）"))))

	// Action buttons
	a.btnStart = a.createCtrl(0, "BUTTON", "开始续期", bsDefPushButton|wsTabStop, 95, 184, 130, 32, idStart, a.fontBody)
	a.btnCancel = a.createCtrl(0, "BUTTON", "取消", bsPushButton|wsTabStop, 238, 184, 96, 32, idCancel, a.fontBody)
	a.btnCopy = a.createCtrl(0, "BUTTON", "复制新链接", bsPushButton|wsTabStop, 492, 184, 130, 32, idCopy, a.fontBody)
	enable(a.btnCancel, false)
	enable(a.btnCopy, false)

	// Progress
	a.progressBar = a.createCtrl(0, "msctls_progress32", "", 0, 18, 228, 604, 20, 0, a.fontBody)
	sendMsg(a.progressBar, pbmSetRange32, 0, 1000)
	a.labelStatus = a.createCtrl(0, "STATIC", "就绪", ssLeft, 18, 254, 604, 20, 0, a.fontBody)

	// Result box
	a.createCtrl(0, "STATIC", "续期结果:", ssLeft, 18, 280, 120, 20, 0, a.fontBody)
	a.editResult = a.createCtrl(wsExClientEdge, "EDIT", "", esMultiLine|esAutoVScroll|esReadOnly|wsVScroll|wsTabStop, 18, 302, 604, 100, 0, a.fontMono)

	// Log box
	a.createCtrl(0, "STATIC", "运行日志:", ssLeft, 18, 412, 120, 20, 0, a.fontBody)
	a.editLog = a.createCtrl(wsExClientEdge, "EDIT", "", esMultiLine|esAutoVScroll|esReadOnly|wsVScroll|wsTabStop, 18, 434, 604, 155, 0, a.fontMono)

	// Populate fallback immediately, then fetch live lifetimes asynchronously.
	a.setLifetimes(gfrenew.FallbackLifetimes, false)
	a.refreshLifetimesAsync()
}

func (a *appState) refreshLifetimesAsync() {
	rawProxy := strings.TrimSpace(getText(a.editProxy))
	setText(a.labelLifetime, "（加载中）")
	enable(a.btnRefresh, false)
	go func() {
		values, live := gfrenew.FetchLifetimesForHelp(rawProxy)
		a.postUI(func() {
			a.setLifetimes(values, live)
			enable(a.btnRefresh, !a.running)
			if live {
				a.appendLog(fmt.Sprintf("已获取官网支持有效期: %s 天", gfrenew.FormatLifetimes(values)))
			} else {
				a.appendLog(fmt.Sprintf("未能实时获取有效期，使用兜底参考: %s 天", gfrenew.FormatLifetimes(values)))
			}
		})
	}()
}

func (a *appState) setRunningState(running bool) {
	a.running = running
	enable(a.btnStart, !running)
	enable(a.btnRefresh, !running)
	enable(a.editURL, !running)
	enable(a.editKey, !running)
	enable(a.comboLifetime, !running)
	enable(a.comboMulti, !running)
	enable(a.editProxy, !running)
	enable(a.editTimeout, !running)
	enable(a.chkVerify, !running)
	enable(a.chkKeepTemp, !running)
	enable(a.btnCancel, running)
}

func (a *appState) startRenew() {
	if a.running {
		return
	}
	targetURL := strings.TrimSpace(getText(a.editURL))
	if !gfrenew.URLPattern.MatchString(targetURL) {
		a.showError("链接无效", "请输入有效的 gigafile.nu 或 gigafile.jp 下载链接。")
		return
	}
	key := getText(a.editKey)
	rawProxy := strings.TrimSpace(getText(a.editProxy))
	proxyURL, err := gfrenew.NormalizeProxyURL(rawProxy)
	if err != nil {
		a.showError("代理地址无效", err.Error())
		return
	}
	timeoutSec, err := strconv.Atoi(strings.TrimSpace(getText(a.editTimeout)))
	if err != nil || timeoutSec <= 0 {
		a.showError("超时无效", "超时秒数必须是正整数。")
		return
	}
	idx := int(sendMsg(a.comboLifetime, cbGetCurSel, 0, 0))
	chosenLifetime := 0
	if idx >= 0 && idx < len(a.lifetimes) {
		chosenLifetime = a.lifetimes[idx]
	}
	multiIdx := int(sendMsg(a.comboMulti, cbGetCurSel, 0, 0))
	multiMode := "matomete"
	if multiIdx == 1 {
		multiMode = "separate"
	}
	verify := sendMsg(a.chkVerify, bmGetCheck, 0, 0) == bstChecked
	keepTemp := sendMsg(a.chkKeepTemp, bmGetCheck, 0, 0) == bstChecked

	client, err := gfrenew.NewHTTPClient(proxyURL, time.Duration(timeoutSec)*time.Second)
	if err != nil {
		a.showError("初始化失败", err.Error())
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.cancelFn = cancel
	a.lastResult = ""
	setText(a.editResult, "")
	setText(a.editLog, "")
	sendMsg(a.progressBar, pbmSetPos, 0, 0)
	enable(a.btnCopy, false)
	a.setRunningState(true)
	a.setStatus("正在获取官网配置...")

	go func() {
		logf := func(msg string) {
			a.postUI(func() { a.appendLog(msg) })
		}
		defer func() {
			a.postUI(func() {
				a.setRunningState(false)
				a.cancelFn = nil
			})
		}()

		logf("原链接: " + targetURL)
		if proxyURL != "" {
			logf("代理: " + proxyURL)
		}

		cfg := gfrenew.FetchSiteConfig(ctx, client)
		a.postUI(func() {
			a.setLifetimes(cfg.Lifetimes, cfg.LifetimesLive)
		})
		if chosenLifetime == 0 || !gfrenew.ContainsInt(cfg.Lifetimes, chosenLifetime) {
			chosenLifetime = gfrenew.MaxInt(cfg.Lifetimes)
		}
		src := "实时获取"
		if !cfg.LifetimesLive {
			src = "兜底参考"
		}
		logf(fmt.Sprintf("官网支持有效期: %s 天 (%s)", gfrenew.FormatLifetimes(cfg.Lifetimes), src))
		logf(fmt.Sprintf("本次有效期: %d 天，上传校验: %v", chosenLifetime, verify))

		a.postUI(func() { a.setStatus("正在解析原链接...") })
		files, finalPageURL, err := gfrenew.ParseDownloadPage(ctx, client, targetURL, logf)
		if err != nil {
			logf("ERROR: " + err.Error())
			a.postUI(func() {
				a.setStatus("解析失败")
				a.showError("解析失败", err.Error())
			})
			return
		}
		logf(fmt.Sprintf("找到 %d 个文件:", len(files)))
		for i, f := range files {
			logf(fmt.Sprintf("  %d. %s (%s)", i+1, f.Name, f.SizeStr))
		}

		var lastUpdate time.Time
		onProgress := func(phase, label string, cur, total int64) {
			now := time.Now()
			if total > 0 && cur < total && now.Sub(lastUpdate) < 100*time.Millisecond {
				return
			}
			lastUpdate = now
			prefix := "下载中"
			if phase == "upload" {
				prefix = "上传中"
			}
			a.postUI(func() {
				a.setProgress(cur, total)
				if total > 0 {
					pct := float64(cur) / float64(total) * 100
					if pct > 100 {
						pct = 100
					}
					a.setStatus(fmt.Sprintf("%s: %s  %.1f%% (%s / %s)",
						prefix, label, pct, gfrenew.BytesToSizeStr(cur), gfrenew.BytesToSizeStr(total)))
				} else {
					a.setStatus(fmt.Sprintf("%s: %s (%s)", prefix, label, gfrenew.BytesToSizeStr(cur)))
				}
			})
		}

		results, _, err := gfrenew.Renew(ctx, gfrenew.Options{
			Client:     client,
			Files:      files,
			PageURL:    finalPageURL,
			Key:        key,
			Lifetime:   chosenLifetime,
			MultiMode:  multiMode,
			Server:     cfg.Server,
			Verify:     verify,
			KeepTemp:   keepTemp,
			Log:        logf,
			OnProgress: onProgress,
		})
		if err != nil {
			logf("ERROR: " + err.Error())
			a.postUI(func() {
				if ctx.Err() != nil {
					a.setStatus("已取消")
				} else {
					a.setStatus("续期失败")
					a.showError("续期失败", err.Error())
				}
			})
			return
		}

		var b strings.Builder
		var urlsOnly []string
		for i, r := range results {
			if i > 0 {
				b.WriteString("\r\n")
			}
			sizePart := ""
			if r.Size != "" {
				sizePart = " (" + r.Size + ")"
			}
			b.WriteString(fmt.Sprintf("%s%s\r\n新链接: %s\r\n删除码: %s\r\n", r.Name, sizePart, r.URL, r.DelKey))
			urlsOnly = append(urlsOnly, r.URL)
		}
		resText := b.String()
		copyText := strings.Join(urlsOnly, "\r\n")
		a.postUI(func() {
			sendMsg(a.progressBar, pbmSetPos, 1000, 0)
			a.setStatus(fmt.Sprintf("续期完成！（有效期 %d 天）", chosenLifetime))
			setText(a.editResult, resText)
			a.lastResult = copyText
			enable(a.btnCopy, copyText != "")
		})
	}()
}

func wndProc(hwnd windows.Handle, uMsg uint32, wParam, lParam uintptr) uintptr {
	switch uMsg {
	case wmAppDispatch:
		if app != nil {
			app.flushUI()
		}
		return 0
	case wmCtlColorStatic:
		if app != nil {
			procSetBkMode.Call(wParam, 1) // TRANSPARENT
			return uintptr(app.bgBrush)
		}
	case wmCommand:
		id := int(wParam & 0xFFFF)
		switch id {
		case idStart:
			app.startRenew()
		case idCancel:
			if app.cancelFn != nil {
				app.setStatus("正在取消...")
				app.cancelFn()
			}
		case idRefresh:
			if !app.running {
				app.refreshLifetimesAsync()
			}
		case idCopy:
			if app.lastResult != "" {
				if copyToClipboard(hwnd, app.lastResult) {
					app.setStatus("已复制新链接到剪贴板")
				} else {
					app.showError("复制失败", "无法写入剪贴板，请手动选中结果复制。")
				}
			}
		}
		return 0
	case wmClose:
		if app != nil && app.cancelFn != nil {
			app.cancelFn()
		}
		procDestroyWindow.Call(uintptr(hwnd))
		return 0
	case wmDestroy:
		if app != nil {
			for _, f := range []windows.Handle{app.fontBody, app.fontTitle, app.fontMono} {
				if f != 0 {
					procDeleteObject.Call(uintptr(f))
				}
			}
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(uMsg), wParam, lParam)
	return r
}

func main() {
	runtime.LockOSThread()
	procSetProcessDPIAware.Call()

	icce := initCommonControlsEx{
		Size: uint32(unsafe.Sizeof(initCommonControlsEx{})),
		ICC:  iccProgressClass | iccStandardClasses,
	}
	procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icce)))

	hdc, _, _ := procGetDC.Call(0)
	dpi := 96
	if hdc != 0 {
		v, _, _ := procGetDeviceCaps.Call(hdc, logPixelSY)
		if v > 0 {
			dpi = int(v)
		}
		procReleaseDC.Call(0, hdc)
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	bgBrush, _, _ := procGetSysColorBrush.Call(colorBtnFace)

	className := utf16Ptr("GFileRenewWindowClass")
	wc := wndClassExW{
		Size:       uint32(unsafe.Sizeof(wndClassExW{})),
		WndProc:    syscall.NewCallback(wndProc),
		Instance:   windows.Handle(hInst),
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(bgBrush),
		ClassName:  className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	app = &appState{
		dpi:     dpi,
		bgBrush: windows.Handle(bgBrush),
	}

	winW := app.sc(656)
	winH := app.sc(642)
	scrW, _, _ := procGetSystemMetrics.Call(0)
	scrH, _, _ := procGetSystemMetrics.Call(1)
	posX := (int(scrW) - winW) / 2
	posY := (int(scrH) - winH) / 2
	if posX < 0 {
		posX = 40
	}
	if posY < 0 {
		posY = 40
	}

	hwndRaw, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr("GFile-Renew"))),
		wsOverlapped|wsCaption|wsSysMenu|wsMinimizeBox|wsVisible,
		uintptr(posX), uintptr(posY),
		uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	app.hwnd = windows.Handle(hwndRaw)
	app.buildControls()

	procShowWindow.Call(uintptr(app.hwnd), swShow)
	procUpdateWindow.Call(uintptr(app.hwnd))

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		isDlg, _, _ := procIsDialogMessageW.Call(uintptr(app.hwnd), uintptr(unsafe.Pointer(&m)))
		if isDlg == 0 {
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}
