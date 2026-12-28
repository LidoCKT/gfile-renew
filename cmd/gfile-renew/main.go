package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/LidoCKT/gfile-renew/internal/gfrenew"
)

var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(rawArgs []string) int {
	wantHelp := false
	preProxy := ""
	for i := 0; i < len(rawArgs); i++ {
		arg := rawArgs[i]
		switch {
		case arg == "-h" || arg == "--help":
			wantHelp = true
		case arg == "--proxy" && i+1 < len(rawArgs):
			preProxy = rawArgs[i+1]
			i++
		case strings.HasPrefix(arg, "--proxy="):
			preProxy = strings.TrimPrefix(arg, "--proxy=")
		}
	}

	var helpLifetimes []int
	var helpLive bool
	if wantHelp {
		helpLifetimes, helpLive = gfrenew.FetchLifetimesForHelp(preProxy)
	}

	fs := flag.NewFlagSet("gfile-renew", flag.ContinueOnError)
	var (
		key        string
		lifetime   int
		proxyRaw   string
		timeoutSec int
		noVerify   bool
		noProgress bool
		keepTemp   bool
		tempDir    string
		multiMode  string
		showVer    bool
	)

	lifetimeHelp := "新链接有效期天数（运行时自动从官网获取最新范围，默认取最大值）"
	if len(helpLifetimes) > 0 {
		if helpLive {
			lifetimeHelp = fmt.Sprintf("新链接有效期天数，默认取官网最大值 %d 天（当前官网支持: %s）",
				gfrenew.MaxInt(helpLifetimes), gfrenew.FormatLifetimes(helpLifetimes))
		} else {
			lifetimeHelp = fmt.Sprintf("新链接有效期天数，默认取最大值 %d 天（兜底参考: %s，当前未能实时获取）",
				gfrenew.MaxInt(helpLifetimes), gfrenew.FormatLifetimes(helpLifetimes))
		}
	}

	fs.StringVar(&key, "k", "", "下载密码（如文件设置了密码）")
	fs.StringVar(&key, "key", "", "下载密码（如文件设置了密码）")
	fs.IntVar(&lifetime, "lifetime", 0, lifetimeHelp)
	fs.StringVar(&proxyRaw, "proxy", "", "代理地址，支持 socks5h/socks5/socks4a/socks4/http/https（省略协议头默认 socks5h://）")
	fs.IntVar(&timeoutSec, "timeout", gfrenew.DefaultTimeout, "连接/响应头超时秒数")
	fs.BoolVar(&noVerify, "no-verify", false, "跳过上传后的 Content-Length 大小校验")
	fs.BoolVar(&noProgress, "no-progress", false, "隐藏进度条")
	fs.BoolVar(&keepTemp, "keep-temp", false, "完成后保留临时下载文件（默认成功后清理）")
	fs.StringVar(&tempDir, "temp-dir", "", "自定义临时下载目录（默认在程序所在目录创建 gfile-renew-temp）")
	fs.StringVar(&multiMode, "multi", "", "多文件输出方式: matomete=打包成单链接, separate=各自独立链接（未指定则交互询问）")
	fs.BoolVar(&showVer, "version", false, "显示版本号并退出")

	fs.Usage = func() {
		out := os.Stdout
		fmt.Fprintf(out, "GFile-Renew (%s) — gigafile.nu / gigafile.jp 链接续期工具\n\n", version)
		fmt.Fprintln(out, "用法:")
		fmt.Fprintln(out, "  gfile-renew <url> [选项]")
		fmt.Fprintln(out, "  gfile-renew [选项] <url>")
		fmt.Fprintln(out, "\n选项:")
		fmt.Fprintf(out, "  -k, --key string       下载密码（如文件设置了密码）\n")
		fmt.Fprintf(out, "  --lifetime int         %s\n", lifetimeHelp)
		fmt.Fprintf(out, "  --proxy string         代理地址，支持 socks5h/socks5/socks4a/socks4/http/https（省略协议头默认 socks5h://）\n")
		fmt.Fprintf(out, "  --timeout int          连接/响应头超时秒数（默认 %d）\n", gfrenew.DefaultTimeout)
		fmt.Fprintf(out, "  --multi string         多文件输出方式: matomete=打包成单链接, separate=各自独立链接（未指定则交互询问）\n")
		fmt.Fprintf(out, "  --temp-dir string      自定义临时下载目录（默认在程序所在目录创建 gfile-renew-temp）\n")
		fmt.Fprintf(out, "  --no-verify            跳过上传后的 Content-Length 大小校验\n")
		fmt.Fprintf(out, "  --no-progress          隐藏进度条\n")
		fmt.Fprintf(out, "  --keep-temp            完成后保留临时下载文件（默认成功后清理）\n")
		fmt.Fprintf(out, "  --version              显示版本号并退出\n")
		fmt.Fprintf(out, "  -h, --help             显示帮助信息（短超时实时获取官网支持的有效期）\n")
		fmt.Fprintln(out, "\n示例:")
		fmt.Fprintln(out, "  gfile-renew https://43.gigafile.nu/0728-610a4859b0c79df2ea7a0de11b1c9471")
		fmt.Fprintln(out, "  gfile-renew https://115.gigafile.jp/1027-... -k 1234")
		fmt.Fprintln(out, "  gfile-renew https://... --multi matomete --proxy socks5h://127.0.0.1:1080")
		fmt.Fprintln(out, "  gfile-renew https://... --lifetime 150 --no-verify")
	}

	// Reorder args so positional <url> works both before and after flags.
	reordered := reorderArgs(rawArgs, map[string]bool{
		"-k": true, "--key": true,
		"--lifetime": true,
		"--proxy":    true,
		"--timeout":  true,
		"--temp-dir": true,
		"--multi":    true,
	})

	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	if showVer {
		fmt.Printf("GFile-Renew %s\n", version)
		return 0
	}

	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "ERROR: 请提供唯一的 gigafile 下载链接（使用 --help 查看用法）")
		return 1
	}
	targetURL := strings.TrimSpace(fs.Arg(0))
	if !gfrenew.URLPattern.MatchString(targetURL) {
		fmt.Fprintf(os.Stderr, "ERROR: 无效的 gigafile 链接: %s\n", targetURL)
		return 1
	}
	if timeoutSec <= 0 {
		fmt.Fprintln(os.Stderr, "ERROR: --timeout 必须是正整数")
		return 1
	}
	if multiMode != "" && multiMode != "matomete" && multiMode != "separate" {
		fmt.Fprintf(os.Stderr, "ERROR: 不支持的 --multi 参数 %q（仅支持 matomete 或 separate）\n", multiMode)
		return 1
	}

	proxyURL, err := gfrenew.NormalizeProxyURL(proxyRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		return 1
	}

	client, err := gfrenew.NewHTTPClient(proxyURL, time.Duration(timeoutSec)*time.Second)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: 初始化网络客户端失败: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Println("GFile-Renew: gigafile 链接续期工具")
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("原链接: %s\n", targetURL)
	if proxyURL != "" {
		fmt.Printf("代理: %s\n", proxyURL)
	}

	// 1) Fetch site config (upload server + live retention days)
	fmt.Println("\n=== 获取官网配置 ===")
	cfg := gfrenew.FetchSiteConfig(ctx, client)
	sourceNote := "实时获取"
	if !cfg.LifetimesLive {
		sourceNote = "兜底参考，未能实时解析"
	}
	fmt.Printf("官网支持有效期: %s 天 (%s)\n", gfrenew.FormatLifetimes(cfg.Lifetimes), sourceNote)
	if cfg.Server != "" {
		fmt.Printf("上传服务器: %s\n", cfg.Server)
	}

	chosenLifetime := gfrenew.MaxInt(cfg.Lifetimes)
	if lifetime != 0 {
		if !gfrenew.ContainsInt(cfg.Lifetimes, lifetime) {
			fmt.Fprintf(os.Stderr, "ERROR: 不支持的有效期 %d 天。当前官网支持: %s\n",
				lifetime, gfrenew.FormatLifetimesComma(cfg.Lifetimes))
			return 1
		}
		chosenLifetime = lifetime
	}
	fmt.Printf("本次有效期: %d 天\n", chosenLifetime)
	verify := !noVerify
	if verify {
		fmt.Println("上传校验: 开启")
	} else {
		fmt.Println("上传校验: 关闭")
	}

	// 2) Parse download page
	fmt.Println("\n=== 解析原链接 ===")
	files, finalPageURL, err := gfrenew.ParseDownloadPage(ctx, client, targetURL, func(msg string) {
		fmt.Println(msg)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		return 1
	}
	fmt.Printf("找到 %d 个文件:\n", len(files))
	for i, f := range files {
		fmt.Printf("  %d. %s  (%s)\n", i+1, f.Name, f.SizeStr)
	}

	// 3) Choose multi-file output mode
	mode := "matomete"
	if len(files) > 1 {
		if multiMode != "" {
			mode = multiMode
		} else {
			mode = promptMultiMode()
		}
		if mode == "matomete" {
			fmt.Println("输出方式: 打包成单链接")
		} else {
			fmt.Println("输出方式: 各自独立链接")
		}
	}

	// 4) Execute renewal
	prog := &gfrenew.TerminalProgress{Enabled: !noProgress}
	results, _, err := gfrenew.Renew(ctx, gfrenew.Options{
		Client:    client,
		Files:     files,
		PageURL:   finalPageURL,
		Key:       key,
		Lifetime:  chosenLifetime,
		MultiMode: mode,
		Server:    cfg.Server,
		Verify:    verify,
		KeepTemp:  keepTemp,
		TempBase:  strings.TrimSpace(tempDir),
		Log: func(msg string) {
			prog.Finish()
			fmt.Println(msg)
		},
		OnProgress: prog.Update,
	})
	prog.Finish()

	if err != nil {
		fmt.Fprintf(os.Stderr, "\nERROR: 续期失败: %v\n", err)
		return 1
	}

	printResult(results, targetURL, chosenLifetime)
	return 0
}

func promptMultiMode() string {
	fmt.Println("\n原链接包含多个文件，续期后如何处理?")
	fmt.Println("  1) 打包成一个まとめ单链接（保持原样）")
	fmt.Println("  2) 各文件分别创建一个单文件链接")
	fmt.Print("输入序号 [1]: ")
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		return "matomete"
	}
	if strings.TrimSpace(line) == "2" {
		return "separate"
	}
	return "matomete"
}

func printResult(results []gfrenew.RenewedItem, originalURL string, lifetime int) {
	fmt.Println("\n" + strings.Repeat("=", 60))
	fmt.Printf("续期完成!（有效期 %d 天）\n", lifetime)
	fmt.Println(strings.Repeat("=", 60))
	fmt.Printf("原链接: %s\n\n", originalURL)
	for i, r := range results {
		sizePart := ""
		if r.Size != "" {
			sizePart = fmt.Sprintf("  (%s)", r.Size)
		}
		fmt.Printf("文件 %d: %s%s\n", i+1, r.Name, sizePart)
		fmt.Printf("  新链接: %s\n", r.URL)
		fmt.Printf("  删除码: %s\n\n", r.DelKey)
	}
	fmt.Println("请妥善保存以上新链接。原链接将在到期后失效。")
}

// reorderArgs moves flags before positional arguments so Go's flag package accepts both orders.
func reorderArgs(args []string, valueFlags map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if valueFlags[arg] && !strings.Contains(arg, "=") && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positional = append(positional, arg)
		}
	}
	return append(flags, positional...)
}
