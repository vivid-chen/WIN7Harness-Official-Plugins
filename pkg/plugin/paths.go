package plugin

import (
	"os"
	"path/filepath"

	"win7harness/internal/core"
)

// PluginsDir 返回插件安装根目录。便携模式自动跟随 data 目录。
func PluginsDir() string { return filepath.Join(core.LocalDataDir(), "plugins") }

// PluginDir 返回某个插件的根目录（含所有版本）。
func PluginDir(id string) string { return filepath.Join(PluginsDir(), id) }

// VersionDir 返回某个插件具体版本的安装目录。
func VersionDir(id, version string) string {
	return filepath.Join(PluginDir(id), version)
}

// TmpDir 返回安装临时目录；与安装目录同卷，保证原子重命名。
func TmpDir() string { return filepath.Join(PluginsDir(), ".tmp") }

// IndexDir 返回索引缓存目录（SPEC-007 使用）。
func IndexDir() string { return filepath.Join(PluginsDir(), ".index") }

// ManifestPath 返回某版本目录内的清单路径。
func ManifestPath(dir string) string { return filepath.Join(dir, ManifestFile) }

// EnsureDirs 创建插件根目录与临时目录。
func EnsureDirs() error {
	for _, d := range []string{PluginsDir(), TmpDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}
