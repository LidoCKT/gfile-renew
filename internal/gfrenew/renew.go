package gfrenew

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

// RenewedItem represents a single output link produced by Renew.
type RenewedItem struct {
	Name   string `json:"name"`
	Size   string `json:"size"`
	URL    string `json:"url"`
	DelKey string `json:"delkey"`
}

// FileStateFunc reports per-file lifecycle state transitions for UI updates.
type FileStateFunc func(index int, name, state, detail string)

// Options configures a complete link renewal workflow.
type Options struct {
	Client      *http.Client
	Files       []FileInfo
	PageURL     string
	Key         string
	Lifetime    int
	MultiMode   string // "matomete" or "separate"
	Server      string
	Verify      bool
	KeepTemp    bool
	TempBase    string // defaults to executable directory
	Log         func(string)
	OnProgress  ProgressFunc
	OnFileState FileStateFunc
}

func defaultTempBase() string {
	exe, err := os.Executable()
	if err == nil {
		return filepath.Dir(exe)
	}
	cwd, err := os.Getwd()
	if err == nil {
		return cwd
	}
	return "."
}

// Renew downloads all parsed files to isolated per-index subdirectories, re-uploads them
// with their real original filenames, optionally verifies Content-Length, and optionally
// bundles multiple files into a matomete link.
func Renew(ctx context.Context, opts Options) ([]RenewedItem, string, error) {
	logf := opts.Log
	if logf == nil {
		logf = func(string) {}
	}
	multiMode := opts.MultiMode
	if multiMode == "" {
		multiMode = "matomete"
	}
	baseDir := opts.TempBase
	if baseDir == "" {
		baseDir = defaultTempBase()
	}
	tempDir := filepath.Join(baseDir, TempDirName)
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return nil, tempDir, fmt.Errorf("创建临时目录失败 (%s): %w", tempDir, err)
	}

	type downloadedFile struct {
		path      string
		realName  string
		sizeStr   string
		localSize int64
	}

	var downloaded []downloadedFile
	logf(fmt.Sprintf("\n=== 第 1 步: 下载 %d 个文件到临时目录 ===", len(opts.Files)))
	logf(fmt.Sprintf("临时目录: %s", tempDir))

	// If a previous session.json exists for a different page URL, clear stale temp files to avoid mix-ups.
	sessionFile := filepath.Join(tempDir, "session.json")
	if prevBytes, err := os.ReadFile(sessionFile); err == nil {
		prevPage := string(prevBytes)
		if prevPage != "" && prevPage != opts.PageURL {
			_ = os.RemoveAll(tempDir)
			_ = os.MkdirAll(tempDir, 0o755)
		}
	}
	_ = os.WriteFile(sessionFile, []byte(opts.PageURL), 0o600)

	for idx, fi := range opts.Files {
		logf(fmt.Sprintf("\n[%d/%d] %s (%s)", idx+1, len(opts.Files), fi.Name, fi.SizeStr))
		itemDir := filepath.Join(tempDir, fmt.Sprintf("%02d", idx+1))
		if err := os.MkdirAll(itemDir, 0o755); err != nil {
			if opts.OnFileState != nil {
				opts.OnFileState(idx, fi.Name, "error", "创建目录失败")
			}
			return nil, tempDir, fmt.Errorf("创建子目录失败: %w", err)
		}

		// Reuse already-downloaded temp file if filename and exact byte size match remote Content-Length.
		hasExisting := false
		if entries, err := os.ReadDir(itemDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && e.Name() != "_downloading.tmp" {
					hasExisting = true
					break
				}
			}
		}
		if hasExisting {
			if probeName, probeSize, probeErr := ProbeRemoteFile(ctx, opts.Client, opts.PageURL, fi.FileID, opts.Key, fi.Name); probeErr == nil && probeSize > 0 {
				safe := SanitizeFilename(probeName)
				if safe == "" {
					safe = fmt.Sprintf("file_%02d", idx+1)
				}
				candidate := filepath.Join(itemDir, safe)
				if stat, statErr := os.Stat(candidate); statErr == nil && !stat.IsDir() && stat.Size() == probeSize {
					downloaded = append(downloaded, downloadedFile{
						path:      candidate,
						realName:  probeName,
						sizeStr:   fi.SizeStr,
						localSize: stat.Size(),
					})
					if opts.OnFileState != nil {
						opts.OnFileState(idx, probeName, "downloaded", "复用缓存")
					}
					logf(fmt.Sprintf("  -> 发现完整本地临时文件，跳过下载直接上传: %s (%s)", probeName, BytesToSizeStr(stat.Size())))
					continue
				}
			}
		}

		if opts.OnFileState != nil {
			opts.OnFileState(idx, fi.Name, "downloading", "下载中")
		}
		tmpDest := filepath.Join(itemDir, "_downloading.tmp")
		realName, localSize, err := DownloadOneFile(
			ctx,
			opts.Client,
			opts.PageURL,
			fi.FileID,
			opts.Key,
			tmpDest,
			fi.Name,
			opts.OnProgress,
		)
		if err != nil {
			if opts.OnFileState != nil {
				opts.OnFileState(idx, fi.Name, "error", "下载失败")
			}
			return nil, tempDir, fmt.Errorf("下载 %s 失败: %w", fi.Name, err)
		}
		safe := SanitizeFilename(realName)
		if safe == "" {
			safe = fmt.Sprintf("file_%02d", idx+1)
		}
		finalDest := filepath.Join(itemDir, safe)
		if err := os.Rename(tmpDest, finalDest); err != nil {
			if opts.OnFileState != nil {
				opts.OnFileState(idx, realName, "error", "保存失败")
			}
			return nil, tempDir, fmt.Errorf("重命名临时文件失败: %w", err)
		}
		downloaded = append(downloaded, downloadedFile{
			path:      finalDest,
			realName:  realName,
			sizeStr:   fi.SizeStr,
			localSize: localSize,
		})
		if opts.OnFileState != nil {
			opts.OnFileState(idx, realName, "downloaded", "已下载")
		}
		logf(fmt.Sprintf("  -> 真实文件名: %s (%s)", realName, BytesToSizeStr(localSize)))
	}

	logf(fmt.Sprintf("\n=== 第 2 步: 重新上传 %d 个文件（有效期 %d 天） ===", len(downloaded), opts.Lifetime))
	uploaded := make([]RenewedItem, 0, len(downloaded))
	for idx, df := range downloaded {
		logf(fmt.Sprintf("\n[%d/%d] 上传 %s", idx+1, len(downloaded), df.realName))
		if opts.OnFileState != nil {
			opts.OnFileState(idx, df.realName, "uploading", "上传中")
		}
		u := &Uploader{
			FilePath:   df.path,
			UploadName: df.realName,
			Client:     opts.Client,
			Lifetime:   opts.Lifetime,
			Server:     opts.Server,
			Workers:    UploadWorkers,
			ChunkSize:  UploadChunkSize,
			Log:        logf,
			OnProgress: opts.OnProgress,
		}
		res, err := u.Upload(ctx)
		if err != nil {
			if opts.OnFileState != nil {
				opts.OnFileState(idx, df.realName, "error", "上传失败")
			}
			return nil, tempDir, fmt.Errorf("上传 %s 失败: %w", df.realName, err)
		}
		if opts.Verify {
			if opts.OnFileState != nil {
				opts.OnFileState(idx, df.realName, "verifying", "校验中")
			}
			if err := VerifyUploadedFile(ctx, opts.Client, res.URL, df.localSize, logf); err != nil {
				if opts.OnFileState != nil {
					opts.OnFileState(idx, df.realName, "error", "校验失败")
				}
				return nil, tempDir, fmt.Errorf("%s 校验未通过（临时文件已保留）: %w", df.realName, err)
			}
			if opts.OnFileState != nil {
				opts.OnFileState(idx, df.realName, "done", "✓ 已校验")
			}
		} else if opts.OnFileState != nil {
			opts.OnFileState(idx, df.realName, "done", "✓ 已上传")
		}
		sizeLabel := df.sizeStr
		if sizeLabel == "" {
			sizeLabel = BytesToSizeStr(df.localSize)
		}
		uploaded = append(uploaded, RenewedItem{
			Name:   df.realName,
			Size:   sizeLabel,
			URL:    res.URL,
			DelKey: res.DelKey,
		})
	}

	var results []RenewedItem
	if len(opts.Files) > 1 && multiMode == "matomete" {
		logf("\n=== 第 3 步: 打包成まとめ单链接 ===")
		urls := make([]string, len(uploaded))
		delKeys := make([]string, len(uploaded))
		for i, item := range uploaded {
			urls[i] = item.URL
			delKeys[i] = item.DelKey
		}
		mato, err := CreateMatomete(ctx, opts.Client, opts.Server, urls, delKeys, opts.Lifetime)
		if err != nil {
			logf(fmt.Sprintf("ERROR: 打包失败 (%v)，将返回各文件独立链接", err))
			results = uploaded
		} else {
			results = []RenewedItem{{
				Name:   "まとめ(打包全部文件)",
				Size:   "",
				URL:    mato.URL,
				DelKey: mato.DelKey,
			}}
		}
	} else {
		results = uploaded
	}

	if !opts.KeepTemp {
		if err := os.RemoveAll(tempDir); err != nil {
			logf(fmt.Sprintf("\n清理临时目录失败: %v，请手动删除 %s", err, tempDir))
		} else {
			logf(fmt.Sprintf("\n已清理临时目录: %s", tempDir))
		}
	}
	return results, tempDir, nil
}
