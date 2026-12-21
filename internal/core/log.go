package core

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	logMu    sync.Mutex
	logFile  *os.File
	logLines []string
	logMax   = 400
	logBytes int64
	// logAutoRotateBytes 运行期日志文件上限，超过后由 Logf 自动轮转为 harness.log.1。
	// 作为变量便于测试调小阈值。
	logAutoRotateBytes int64 = 2 << 20
)

// InitLog 打开日志文件（失败也不致命，只影响日志查看）。
func InitLog() {
	logMu.Lock()
	defer logMu.Unlock()
	_ = os.MkdirAll(LocalDataDir(), 0o755)
	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
	f, err := os.OpenFile(LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err == nil {
		logFile = f
		if st, serr := f.Stat(); serr == nil {
			logBytes = st.Size()
		}
	}
}

// Logf 记录一行日志，同时进入内存环形队列供 UI 展示。
// 写入前统一脱敏；运行期超过上限自动轮转，长期运行不会撑满磁盘。
func Logf(format string, args ...interface{}) {
	line := RedactText(fmt.Sprintf(format, args...))
	stamp := time.Now().Format("2006-01-02 15:04:05")
	full := stamp + "  " + line
	logMu.Lock()
	logLines = append(logLines, full)
	if len(logLines) > logMax {
		logLines = logLines[len(logLines)-logMax:]
	}
	if logFile != nil {
		n, _ := logFile.WriteString(full + "\r\n")
		logBytes += int64(n)
		if logAutoRotateBytes > 0 && logBytes >= logAutoRotateBytes {
			rotateLogLocked(logAutoRotateBytes)
		}
	}
	logMu.Unlock()
}

// RecentLogs 返回最近的日志行（供设置页展示）。
func RecentLogs() []string {
	logMu.Lock()
	logLinesCopy := make([]string, len(logLines))
	copy(logLinesCopy, logLines)
	logMu.Unlock()
	out := make([]string, len(logLinesCopy))
	for i, line := range logLinesCopy {
		out[i] = RedactText(line)
	}
	return out
}

// CloseLog 关闭日志句柄。
func CloseLog() {
	logMu.Lock()
	defer logMu.Unlock()
	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
}

// LogTail 读取日志文件末尾 n 行（逐行脱敏）；文件不可读时退回内存队列。
func LogTail(n int) []string {
	if n <= 0 {
		n = 200
	}
	data, err := os.ReadFile(LogPath())
	if err != nil {
		return RecentLogs()
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i := range lines {
		lines[i] = RedactText(lines[i])
	}
	return lines
}

// LogSize 返回日志文件大小（字节）。
func LogSize() int64 {
	if info, err := os.Stat(LogPath()); err == nil {
		return info.Size()
	}
	return 0
}

// rotateLogLocked 在持有 logMu 时执行轮转：harness.log → harness.log.1，重建新日志文件。
func rotateLogLocked(max int64) bool {
	if max <= 0 {
		max = 2 << 20
	}
	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
	_ = os.Remove(LogPath() + ".1")
	if err := os.Rename(LogPath(), LogPath()+".1"); err != nil {
		// 轮转失败（文件被占用等）：恢复追加句柄，重置计数避免每行都重试。
		if f, e := os.OpenFile(LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); e == nil {
			logFile = f
		}
		logBytes = 0
		return false
	}
	logBytes = 0
	if f, err := os.OpenFile(LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		logFile = f
		msg := time.Now().Format("2006-01-02 15:04:05") +
			fmt.Sprintf("  日志超过 %d KB，已轮转为 harness.log.1\r\n", max/1024)
		if n, werr := logFile.WriteString(msg); werr == nil {
			logBytes += int64(n)
		}
	}
	return true
}

// RotateLogIfBig 日志超过 max 字节时轮转为 harness.log.1，避免长期运行撑满磁盘。
func RotateLogIfBig(max int64) bool {
	if max <= 0 {
		max = 2 << 20
	}
	logMu.Lock()
	defer logMu.Unlock()
	if logFile == nil {
		if st, err := os.Stat(LogPath()); err != nil || st.Size() <= max {
			return false
		}
		return rotateLogLocked(max)
	}
	if logBytes <= max && LogSize() <= max {
		return false
	}
	return rotateLogLocked(max)
}
