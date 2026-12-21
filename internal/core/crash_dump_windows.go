//go:build windows

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// MiniDumpWriteDump 的 MINIDUMP_TYPE。只带数据段，避免把完整内存/凭据写进文件；
// 对本地排障足够，体积也远小于 Full dump。
const miniDumpWithDataSegs = 0x00000001

var (
	dbghelpDLL            = syscall.NewLazyDLL("dbghelp.dll")
	procMiniDumpWriteDump = dbghelpDLL.NewProc("MiniDumpWriteDump")
	kernel32DLL           = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess = kernel32DLL.NewProc("GetCurrentProcess")
)

// WriteCrashDump 把当前进程写成一个 minidump，供 WinDbg/Visual Studio 分析。
// 失败不致命：文本崩溃报告仍会保留。Windows 7 自带 dbghelp.dll 支持该 API。
func WriteCrashDump(kind string) (string, error) {
	if err := os.MkdirAll(CrashDir(), 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("crash-%s-%09d-%s.dmp", time.Now().Format("20060102-150405"), time.Now().UnixNano()%1000000000, sanitizeDumpKind(kind))
	path := filepath.Join(CrashDir(), name)
	f, err := os.Create(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	cur, _, _ := procGetCurrentProcess.Call()
	r, _, callErr := procMiniDumpWriteDump.Call(
		cur,
		uintptr(os.Getpid()),
		f.Fd(),
		miniDumpWithDataSegs,
		0, 0, 0,
	)
	if r == 0 {
		_ = os.Remove(path)
		return "", fmt.Errorf("MiniDumpWriteDump: %v", callErr)
	}
	return path, nil
}

func sanitizeDumpKind(kind string) string {
	out := make([]rune, 0, 24)
	for _, r := range kind {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			out = append(out, r)
		}
		if len(out) >= 24 {
			break
		}
	}
	if len(out) == 0 {
		return "crash"
	}
	return string(out)
}
