package core

import (
	"path/filepath"

	"win7harness/internal/core/paths"
)

// 路径与便携模式实现已移到 core/paths；这里保留 core 的公开函数，
// 避免 19 个导入包一次性改 import。新代码可直接依赖 core/paths。

func DataDir() string           { return paths.DataDir() }
func PortableMode() bool        { return paths.PortableMode() }
func ExeDir() string            { return paths.ExeDir() }
func LocalDataDir() string      { return paths.LocalDataDir() }
func SessionsDir() string       { return paths.SessionsDir() }
func LogPath() string           { return paths.LogPath() }
func ConfigPath() string        { return paths.ConfigPath() }
func BrowserProfileDir() string { return filepath.Join(paths.LocalDataDir(), "browser-profile") }
