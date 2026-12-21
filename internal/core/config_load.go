package core

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func Load() *Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	c := DefaultConfig()
	configReadOnly = false
	data, err := os.ReadFile(ConfigPath())
	if err == nil && len(data) > 0 {
		configReadOnly = false
		// Win7 记事本另存为 UTF-8 会带 BOM；JSON 解析器不认。
		// 不剥掉就会把整份配置判成"损坏"并回退默认，用户 Key/模型全丢。
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		// 严格路径：直接解析并覆盖 c，绝不遮蔽 c——
		// 之前的写法 c := &Config{} 只在局部可见，函数继续用外层 DefaultConfig()，
		// 导致所有用户保存的 Key/模型名/地址静默丢失（只在运行态生效，不落盘）。
		if jerr := json.Unmarshal(data, c); jerr == nil {
			c = mergeConfig(DefaultConfig(), c)
			lastConfigErr = ""
		} else if tc, bad, terr := tolerantLoad(data); terr == nil {
			// 容错解析：只有坏的字段回退默认，其余设置保留
			c = mergeConfig(DefaultConfig(), tc)
			if len(bad) > 0 {
				lastConfigErr = "配置文件有坏字段已按默认重置：" + strings.Join(bad, "、")
				// 先把密钥解密/锁定状态准备好，再写回修复后的配置；
				// 否则便携模式会在“尚未 loadProviderKeys”时把密文当成空值清掉。
				c.loadProviderKeys()
				// 把修好的配置落盘：用户保留好的设置，不会每次启动都再警告一次
				if werr := c.saveLocked(); werr != nil {
					Logf("config: 修复后的配置落盘失败（%v），本次继续运行", werr)
				} else {
					lastConfigErr += "（已修好并写回，下次启动不再提示）"
					Logf("config: 容错解析生效，坏字段已按默认重置：%s", strings.Join(bad, "、"))
				}
			} else {
				lastConfigErr = ""
			}
		} else {
			// v1.29：以前这里 json 解析失败就当没配过，用户的所有设置凭空消失且毫无提示。
			// 现在先备份再按默认启动，并把原因留给界面播报。
			if bak, qerr := Quarantine(ConfigPath()); qerr == nil {
				lastConfigErr = "配置文件损坏，已备份为 " + filepath.Base(bak) + "，本次按默认配置启动"
			} else {
				configReadOnly = true
				lastConfigErr = "配置文件损坏且无法备份：" + terr.Error() + "；本次禁止自动保存"
			}
		}
	} else if err != nil && !os.IsNotExist(err) {
		// 瞬时锁文件、ACL 拒绝、漫游目录不可达：不能当成“没有配置”。
		// 否则关闭程序时默认配置会把用户原文件覆盖掉。
		configReadOnly = true
		lastConfigErr = "配置文件读取失败（" + err.Error() + "），本次按默认配置启动并禁止自动保存；请修复文件/关闭占用后重启"
	} else if err == nil {
		// 0 字节文件通常是写盘中断/杀软清空，不能静默当新装。
		configReadOnly = true
		lastConfigErr = "配置文件为空（0 字节），本次按默认配置启动并禁止自动保存；请检查 " + ConfigPath()
	}
	c.loadProviderKeys()
	c.Version = Version
	c.Normalize()
	// 老版本把所有数据放在漫游 %APPDATA%；首次升级时把大目录迁到本机。
	MigrateLocalData()
	current = c.Clone()
	// 内存档位是全局运行时状态，配置一加载就同步，保证所有入口行为一致。
	SetLowMemory(c.LowMemory)
	return c
}

// mergeConfig 用已存配置覆盖默认值，同时补齐新增的接入预设。
//
// v1.32 起不再揣测用户的模型名：已存配置里的 provider / model / Key 原样保留，
// 只把新增的内置“接入方式”（OpenCode Go、自定义、本地）按 ID 补进去。
// 这样既不会把用户配好的模型改成我们猜的名字，也不会把旧 Key 覆盖掉。
func mergeConfig(def *Config, saved *Config) *Config {
	if len(saved.Providers) == 0 {
		saved.Providers = def.Providers
		saved.PresetVersion = def.PresetVersion
		if strings.TrimSpace(saved.Model) == "" {
			saved.Model = def.Model
		}
		return saved
	}

	byID := map[string]Provider{}
	for _, p := range saved.Providers {
		byID[p.ID] = p
	}
	merged := append([]Provider{}, saved.Providers...)
	for _, p := range def.Providers {
		if _, ok := byID[p.ID]; !ok {
			merged = append(merged, p)
		}
	}
	saved.Providers = merged
	saved.PresetVersion = def.PresetVersion
	return saved
}
