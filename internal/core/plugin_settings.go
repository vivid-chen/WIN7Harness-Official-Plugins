package core

import (
	"errors"
	"fmt"
	"strings"
)

const (
	// PluginSettingsMaxKeys 是单个插件设置的键数上限。
	PluginSettingsMaxKeys = 64
	// PluginSettingKeyMax 是设置键长度上限。
	PluginSettingKeyMax = 48
	// PluginSettingValueMax 是单个设置值的字节上限。
	PluginSettingValueMax = 4096
)

// validPluginSettingKey 与插件清单的键规则一致：小写字母开头，只含 a-z0-9_。
func validPluginSettingKey(k string) bool {
	for i := 0; i < len(k); i++ {
		c := k[i]
		ok := c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_'
		if !ok || i == 0 && (c < 'a' || c > 'z') {
			return false
		}
	}
	return true
}

// PluginSetting 返回插件某项设置的明文值。
//
// 设置整体以 DPAPI 密文保存；解密失败（配置来自其他用户/机器）时返回 false，
// 调用方应按“未配置”处理。
func PluginSetting(rec PluginConfig, key string) (string, bool) {
	enc, ok := rec.SettingsEnc[strings.TrimSpace(key)]
	if !ok || enc == "" {
		return "", false
	}
	v, err := openSecret(enc)
	if err != nil {
		Logf("config: 插件 %s 的设置 %s 无法解密：%v", rec.ID, key, err)
		return "", false
	}
	return v, true
}

// PluginSettings 返回插件全部设置的明文副本（解密失败项被跳过）。
func PluginSettings(rec PluginConfig) map[string]string {
	if len(rec.SettingsEnc) == 0 {
		return nil
	}
	out := make(map[string]string, len(rec.SettingsEnc))
	for k := range rec.SettingsEnc {
		if v, ok := PluginSetting(rec, k); ok {
			out[k] = v
		}
	}
	return out
}

// SetPluginSettings 合并写入插件设置（空值删除该项）并加密。
//
// 调用方负责随后保存配置；键必须由插件清单声明，长度与数量在这里兜底限制。
func SetPluginSettings(c *Config, id string, values map[string]string) error {
	if c == nil {
		return errors.New("配置为空")
	}
	id = strings.TrimSpace(id)
	idx := -1
	for i := range c.Plugins {
		if c.Plugins[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("插件 %s 未安装", id)
	}
	p := &c.Plugins[idx]
	if p.SettingsEnc == nil {
		p.SettingsEnc = map[string]string{}
	}
	for k, v := range values {
		k = strings.TrimSpace(k)
		if k == "" || len(k) > PluginSettingKeyMax || !validPluginSettingKey(k) {
			return fmt.Errorf("设置键不合法：%q", k)
		}
		if strings.TrimSpace(v) == "" {
			delete(p.SettingsEnc, k)
			continue
		}
		if len(v) > PluginSettingValueMax {
			return fmt.Errorf("设置 %s 超过 %d 字节", k, PluginSettingValueMax)
		}
		enc, err := sealSecret(v)
		if err != nil {
			return fmt.Errorf("加密设置 %s 失败：%w", k, err)
		}
		p.SettingsEnc[k] = enc
	}
	if len(p.SettingsEnc) > PluginSettingsMaxKeys {
		return fmt.Errorf("插件设置超过 %d 项", PluginSettingsMaxKeys)
	}
	return nil
}
