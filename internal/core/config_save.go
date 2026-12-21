package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Save 原子写盘。
func (c *Config) Save() error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if configReadOnly {
		return errors.New("配置读取失败或为空，已禁止保存；请修复/关闭占用后重启，避免默认配置覆盖原文件")
	}
	return c.saveLocked()
}

// forDisk 返回落盘副本：明文 APIKey 一律不落盘。
// 便携模式用 U 盘密码加密；标准模式用 DPAPI。
func (c *Config) forDisk() (*Config, error) {
	cp := *c
	cp.Providers = make([]Provider, len(c.Providers))
	copy(cp.Providers, c.Providers)

	if PortableMode() {
		keys := map[string]string{}
		for _, p := range c.Providers {
			if strings.TrimSpace(p.APIKey) != "" {
				keys[p.ID] = p.APIKey
			}
		}
		if strings.TrimSpace(c.PortableSecrets) != "" && portablePassword == "" {
			// 没解锁时不能改密文，也不能把“内存里没有 Key”误判成用户删除了 Key。
			// 这里用 portablePassword 而不是 portableLocked：容错修复/早期保存可能发生在
			// loadProviderKeys 之前，此时 portableLocked 还是 false，但密文必须原样保留。
			cp.PortableSecrets = c.PortableSecrets
		} else if len(keys) > 0 {
			if portablePassword == "" {
				return nil, ErrPortablePasswordRequired
			}
			payload, err := json.Marshal(portableSecretsPayload{Version: 1, Keys: keys})
			if err != nil {
				return nil, err
			}
			enc, err := sealPortableSecrets(payload, portablePassword)
			if err != nil {
				return nil, fmt.Errorf("加密 U 盘 API Key 失败：%w", err)
			}
			cp.PortableSecrets = enc
		} else {
			cp.PortableSecrets = ""
		}
		for i := range cp.Providers {
			cp.Providers[i].APIKey = ""
			cp.Providers[i].APIKeyEnc = ""
		}
		return &cp, nil
	}

	for i := range cp.Providers {
		p := &cp.Providers[i]
		if p.APIKey == "" {
			continue
		}
		enc, err := sealSecret(p.APIKey)
		if err != nil {
			return nil, fmt.Errorf("加密 provider %s 的 API Key 失败：%w", p.ID, err)
		}
		p.APIKey = ""
		p.APIKeyEnc = enc
	}
	return &cp, nil
}

// saveLocked 原子写配置（调用方需持 cfgMu）。
func (c *Config) saveLocked() error {
	if err := os.MkdirAll(DataDir(), 0o755); err != nil {
		return err
	}
	cp, err := c.forDisk()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(cp, "  ", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(ConfigPath(), data, 0o644)
}
