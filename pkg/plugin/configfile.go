package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"

	"win7harness/internal/core"
)

// PluginConfigEnv 是宿主注入给原生插件的环境变量，值为配置文件路径。
// 插件自己的 mcp.env 不能覆盖它。
const PluginConfigEnv = "WIN7H_PLUGIN_CONFIG"

// PluginConfigPath 返回插件配置文件位置（跨版本共享，不随升级删除）。
func PluginConfigPath(id string) string {
	return filepath.Join(core.LocalDataDir(), "plugin-data", id, "config.json")
}

// writePluginConfig 把清单默认值与已保存设置合并，只保留声明过的键，
// 写成插件可读的 config.json。清单没有 settings 时不生成文件。
func writePluginConfig(rec core.PluginConfig, m *Manifest) (string, error) {
	if m == nil || len(m.Settings) == 0 {
		return "", nil
	}
	stored := core.PluginSettings(rec)
	values := make(map[string]string, len(m.Settings))
	for _, f := range m.Settings {
		if v, ok := stored[f.Key]; ok {
			values[f.Key] = v
		} else if f.Default != "" {
			values[f.Key] = f.Default
		}
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	path := PluginConfigPath(m.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := core.WriteFileAtomic(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}
