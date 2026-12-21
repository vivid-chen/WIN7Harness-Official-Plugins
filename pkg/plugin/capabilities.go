package plugin

import (
	"fmt"
	"strings"

	"win7harness/internal/core"
)

// WASMCapabilityCodes 是 WASM 插件可由用户单独管理的宿主能力。
// 只有清单声明过的能力才会真正出现在授予列表里。
var WASMCapabilityCodes = []string{"fs.read", "fs.write", "net.http"}

// CapabilityGrant 是一项 WASM 能力的当前授予状态。
type CapabilityGrant struct {
	Code     string `json:"code"`
	Label    string `json:"label"`
	Desc     string `json:"desc"`
	Declared bool   `json:"declared"` // 清单是否声明
	Granted  bool   `json:"granted"`  // 实际是否开放给宿主
}

// CapabilityInfo 返回能力的展示文案。
func CapabilityInfo(code string) (label, desc string) {
	switch code {
	case "fs.read":
		return "读取工作区文件", "WASM 插件可读取工作区内的文件。"
	case "fs.write":
		return "写入工作区文件", "WASM 插件可创建、修改工作区内的文件。"
	case "net.http":
		return "访问白名单网络", "WASM 插件可访问清单声明的 HTTP 域名白名单。"
	default:
		return code, "未知能力。"
	}
}

// CapabilityGrants 汇总清单声明与用户撤销记录；未声明的能力不会显示。
func CapabilityGrants(rec core.PluginConfig, m *Manifest) []CapabilityGrant {
	if m == nil {
		return nil
	}
	out := make([]CapabilityGrant, 0, len(WASMCapabilityCodes))
	for _, code := range WASMCapabilityCodes {
		if !hasPermission(m.Permissions, code) {
			continue
		}
		label, desc := CapabilityInfo(code)
		out = append(out, CapabilityGrant{
			Code: code, Label: label, Desc: desc,
			Declared: true, Granted: !capabilityDisabled(rec, code),
		})
	}
	return out
}

func capabilityDisabled(rec core.PluginConfig, code string) bool {
	for _, c := range rec.DisabledCapabilities {
		if strings.EqualFold(strings.TrimSpace(c), code) {
			return true
		}
	}
	return false
}

// capabilityGranted 判断清单权限是否同时被用户授予。
func capabilityGranted(rec core.PluginConfig, code string) bool {
	return !capabilityDisabled(rec, code)
}

// SetCapability 授予或撤销一个已声明的能力并保存配置。
func SetCapability(cfg *core.Config, id, code string, granted bool, save func(*core.Config) error) error {
	if cfg == nil || save == nil {
		return fmt.Errorf("能力设置失败：配置未加载")
	}
	id = strings.TrimSpace(id)
	code = strings.TrimSpace(code)
	valid := false
	for _, c := range WASMCapabilityCodes {
		if c == code {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("能力设置失败：未知能力 %q", code)
	}
	idx := -1
	for i, p := range cfg.Plugins {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("能力设置失败：插件 %s 未安装", id)
	}
	rec := cfg.Plugins[idx]
	m, err := ManifestFor(rec)
	if err != nil {
		return fmt.Errorf("能力设置失败：读取清单：%w", err)
	}
	if !hasPermission(m.Permissions, code) {
		return fmt.Errorf("能力设置失败：插件 %s 未声明 %s", id, code)
	}
	disabled := make([]string, 0, len(rec.DisabledCapabilities)+1)
	for _, c := range rec.DisabledCapabilities {
		c = strings.TrimSpace(c)
		if c == "" || strings.EqualFold(c, code) {
			continue
		}
		disabled = append(disabled, c)
	}
	if !granted {
		disabled = append(disabled, code)
	}
	cfg.Plugins[idx].DisabledCapabilities = disabled
	if err := save(cfg); err != nil {
		return fmt.Errorf("能力设置保存失败：%w", err)
	}
	return nil
}
