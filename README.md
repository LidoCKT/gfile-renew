# GFile-Renew

> [!NOTE]
> **推荐使用新版统一项目 [Share-Renew](https://github.com/LidoCKT/Share-Renew)**：同时支持 **GigaFile** 与 **Transfer.it**，提供 Windows / macOS 图形界面与全平台 CLI。后续新功能与维护将主要在 `Share-Renew` 中进行。

**GFile-Renew** 是一个使用 Go 语言编写的 **gigafile.nu / gigafile.jp 链接续期工具**。

由于 gigafile 不支持直接延长已有链接的有效期，“续期”只能通过 **下载旧文件 → 重新上传 → 生成新链接** 来完成。GFile-Renew 将整个流程自动化，提供零运行时依赖的单文件可执行程序，并在 `win-x64` 上同时提供 **CLI** 与基于 **Wails v2 + WebView2** 的现代图形界面（GUI）。

参考与灵感来源：[fireattack/gfile](https://github.com/fireattack/gfile)（遵循其 3.3.2 的域名与 Cookie 处理思路）。

## 功能特性

- **多平台单文件分发**：通过 GitHub Actions 自动构建 `win-x64`（CLI + Wails WebView2 GUI）、`linux-x64`、`linux-arm64`。
- **保留原始真实文件名**：多文件下载到按序号隔离的临时子目录（`gfile-renew-temp/01/原文件名`），避免重名覆盖，上传时显式传递从 `Content-Disposition` 提取的真实文件名，**不再叠加 `01_` 前缀**，避免多次续期前缀堆积或破坏分卷压缩包/字幕配对。
- **动态获取官网保存期限**：启动时请求 `https://gigafile.nu/`（失败自动回退 `https://gigafile.jp/`），一次请求复用提取上传服务器与 `gf_meter.js`，去除 JS 注释后解析实时支持的保存期限列表（失败回退兜底参考 `5/7/14/30/60/100/150`）。
- **域名与 Cookie 一致性**：不强制将 `.nu` 改为 `.jp`，解析下载页后统一以重定向后的最终 URL 请求真实文件名接口与 `download.php`（`dlkey` 自动 URL 编码），配合 `CookieJar` 严格按域管理 Cookie。
- **内置代理支持**：原生支持 `socks5h://`、`socks5://`、`socks4a://`、`socks4://`、`http://`、`https://`（省略协议头默认按 `socks5h://` 补全），无需额外依赖；留空时自动尊重环境变量 `HTTP_PROXY` / `HTTPS_PROXY` / `ALL_PROXY`。
- **上传完整性校验（默认开启）**：上传完成后仅读取新链接 `download.php` 的 `Content-Length` 响应头与本地大小比对，不重新下载文件本体（可通过 `--no-verify` 关闭）。
- **稳健的分块并发上传**：10 MB 分块、4 并发上传、有序收尾、有限重试（指数退避）、`Ctrl+C` / 取消按钮可立即中止且不死锁；默认拦截 0 字节文件。
- **支持 `--help` 实时范围**：运行 `--help` 时使用 3 秒短超时尝试实时拉取官网当前支持的有效期列表（支持配合 `--proxy` 使用），失败静默回退并标注。

## 下载与使用

从 GitHub Actions Artifacts 或 [Releases](../../releases) 下载对应平台的压缩包：

- `gfile-renew-win-x64.zip`：包含 `gfile-renew.exe`（CLI）与 `gfile-renew-gui.exe`（GUI），两者均可**单独运行**，互不依赖
- `gfile-renew-linux-x64.tar.gz`：包含 `gfile-renew`（CLI）
- `gfile-renew-linux-arm64.tar.gz`：包含 `gfile-renew`（CLI）

### Windows 图形界面（GUI）

直接双击 `gfile-renew-gui.exe` 即可启动（基于 Wails v2 + Windows 10/11 自带 WebView2，无需 Node/Python 或安装额外运行库）：

1. 启动时自动检测剪贴板中的 gigafile 链接并提示一键填入，也可直接粘贴。
2. 自动异步拉取官网当前支持的保存期限并默认选中最大值（点右上角状态徽章可随时刷新）。
3. 可配置密码、多文件输出方式（打包单链接 / 各自独立）、代理、超时、上传后校验与保留临时文件。
4. 实时展示整体进度条、传输速度与单文件校验状态，详细日志默认折叠按需展开。
5. 内置 **历史记录**（支持搜索/复制/清空）与 **默认设置**（记住代理地址、剪贴板自动检测、浅色/深色/跟随系统主题、自定义临时下载目录），配置保存在本机用户配置目录。

### 命令行（CLI）

支持 `<url>` 放在参数前或参数后：

```bash
# 最简单：自动使用官网当前最大保存期限续期（多文件会交互询问）
gfile-renew https://43.gigafile.nu/0728-610a4859b0c79df2ea7a0de11b1c9471

# 带密码
gfile-renew https://115.gigafile.jp/1027-... -k 1234

# 走 SOCKS5h 代理 + 指定保存期限 + 多文件打包
gfile-renew https://... --proxy socks5h://127.0.0.1:1080 --lifetime 150 --multi matomete

# 查看实时帮助（也可配合 --proxy）
gfile-renew --help
```

| 参数 | 说明 |
|------|------|
| `url` | gigafile 下载链接（支持 `.nu` 与 `.jp`，必填） |
| `-k, --key` | 下载密码（文件设了密码时使用） |
| `--lifetime N` | 新链接有效期天数；未指定时默认取官网当前最大值；传入不支持的值会报错并列出当前范围 |
| `--proxy URL` | 代理地址，支持 `socks5h` / `socks5` / `socks4a` / `socks4` / `http` / `https`（省略协议头默认 `socks5h://`） |
| `--timeout SEC` | 连接 / 响应头超时秒数（默认 `30`，不会误杀大文件传输） |
| `--multi` | 多文件输出方式：`matomete`（打包成单链接）或 `separate`（各自独立链接）；未指定则交互询问 |
| `--temp-dir DIR` | 自定义临时下载目录（默认在程序所在目录创建 `gfile-renew-temp`） |
| `--no-verify` | 跳过上传后的 `Content-Length` 大小校验 |
| `--no-progress` | 隐藏终端进度条 |
| `--keep-temp` | 完成后保留临时下载文件（默认成功后自动清理，失败时保留以便排查） |
| `--version` | 显示版本号并退出 |
| `-h, --help` | 显示帮助信息（短超时实时获取官网支持的有效期） |

## 从源码编译

需要 Go 1.26 或更高版本（纯 Go，无 CGO 依赖）：

```bash
# 运行测试
go test -v ./...

# linux-x64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o gfile-renew ./cmd/gfile-renew

# linux-arm64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o gfile-renew ./cmd/gfile-renew

# win-x64 (CLI + Wails v2 WebView2 GUI)
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o gfile-renew.exe ./cmd/gfile-renew
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -tags "desktop,production" -ldflags "-s -w -H=windowsgui" -o gfile-renew-gui.exe ./cmd/gfile-renew-gui
```

## 注意事项

- 续期会生成新链接，原链接在到期后仍会失效，请及时替换已分享的链接。
- 运行时需要在程序所在目录（或自定义临时目录）预留足够磁盘空间用于存放临时下载文件。

## 开源协议

本项目采用 [MIT License](LICENSE) 开源。
