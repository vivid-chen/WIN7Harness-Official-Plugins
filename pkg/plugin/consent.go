package plugin

import (
	"strings"

	"win7harness/internal/core"
)

// PermissionDiff 返回 declared 中不在 consented 里的权限，保持 declared 顺序。
// 比较忽略大小写与首尾空白；空权限忽略。
func PermissionDiff(consented, declared []string) []string {
	have := make(map[string]bool, len(consented))
	for _, c := range consented {
		have[strings.ToLower(strings.TrimSpace(c))] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, c := range declared {
		key := strings.ToLower(strings.TrimSpace(c))
		if key == "" || have[key] || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}

// ConsentedFor 返回记录的权限快照；旧配置为空时回退到当前已安装清单。
// 回退只用于判断升级扩张，不会把结果写回配置。
func ConsentedFor(rec core.PluginConfig) []string {
	if len(rec.ConsentedPermissions) > 0 {
		return rec.ConsentedPermissions
	}
	if m, err := ManifestFor(rec); err == nil {
		return m.Permissions
	}
	return nil
}
