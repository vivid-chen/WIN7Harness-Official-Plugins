// Package paths 负责 WIN7 Harness 的数据/配置/日志路径与便携模式判定。
// 它不依赖 core 的其他部分，便于单独测试，也避免 config.go 继续膨胀。
package paths

import (
	"os"
	"path/filepath"
)

// DataDir 返回漫游配置目录（%APPDATA%\WIN7Harness）。
// 只放 config/skills/commands 等小文件；会话、索引、日志、快照、更新包
// 放 LocalDataDir，避免域漫游配置在登录/注销时同步几百 MB。
func DataDir() string {
	if d := os.Getenv("WIN7HARNESS_HOME"); d != "" {
		return d
	}
	// 便携模式：数据放在 exe 同级 data 目录，U 盘拷贝即走即用
	if PortableMode() {
		return filepath.Join(ExeDir(), "data")
	}
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, "WIN7Harness")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".win7harness")
}

// PortableMode 判断是否运行在便携（绿色）模式：优先看环境变量，其次看 exe 同级标记文件。
func PortableMode() bool {
	if v := os.Getenv("WIN7HARNESS_PORTABLE"); v == "1" || v == "true" {
		return true
	}
	dir := ExeDir()
	found := false
	for _, name := range []string{"portable.flag", "portable.txt"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	// 介质可能写保护（只读 U 盘、光盘），不能写就回退到用户配置目录
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		return false
	}
	probe := filepath.Join(data, ".writable")
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return false
	}
	f.Close()
	os.Remove(probe)
	return true
}

// ExeDir 返回可执行文件所在目录，便携模式下作为工作目录默认值。
func ExeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// LocalDataDir 返回本机缓存目录（%LOCALAPPDATA%\WIN7Harness）。
// 便携模式/测试 home 下与 DataDir 相同，保证绿色版和单测行为不变。
func LocalDataDir() string {
	if d := os.Getenv("WIN7HARNESS_HOME"); d != "" {
		return d
	}
	if PortableMode() {
		return filepath.Join(ExeDir(), "data")
	}
	if base, err := os.UserCacheDir(); err == nil && base != "" {
		return filepath.Join(base, "WIN7Harness")
	}
	return DataDir()
}

// SessionsDir 会话持久化目录（本机，不进漫游配置）。
func SessionsDir() string { return filepath.Join(LocalDataDir(), "sessions") }

// LogPath 日志文件路径（本机）。
func LogPath() string { return filepath.Join(LocalDataDir(), "harness.log") }

// ConfigPath 配置文件路径。
func ConfigPath() string { return filepath.Join(DataDir(), "config.json") }
