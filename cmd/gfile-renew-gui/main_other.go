//go:build !windows

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "GFile-Renew GUI 仅在 Windows (win-x64) 平台上提供。请使用 CLI 版本 gfile-renew。")
	os.Exit(1)
}
