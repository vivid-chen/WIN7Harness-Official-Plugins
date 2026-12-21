package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// loadProviderKeys 按运行模式还原 API Key。
//
//   - 标准模式：DPAPI 密文 -> 内存明文；
//   - 便携模式且存在 portable_secrets：先保持锁定，等用户输入 U 盘密码；
//   - 便携模式但没有 portable_secrets：兼容旧版 DPAPI 配置，能解就解。
func (c *Config) loadProviderKeys() {
	portableLocked = false
	portablePassword = ""
	if PortableMode() && strings.TrimSpace(c.PortableSecrets) != "" {
		for i := range c.Providers {
			c.Providers[i].APIKey = ""
		}
		portableLocked = true
		return
	}
	if !PortableMode() && strings.TrimSpace(c.PortableSecrets) != "" {
		SetStartupWarning("配置里有 U 盘密码加密的 API Key，但当前不是便携模式；请用 U 盘启动，或在设置里重新填写 Key")
	}
	c.decryptProviderKeys()
}

// decryptProviderKeys 把 DPAPI 密文还原到内存里的 APIKey。
// 解密失败（配置来自其他用户/机器）时清掉不可用的密文，让用户重新填。
func (c *Config) decryptProviderKeys() {
	for i := range c.Providers {
		p := &c.Providers[i]
		if strings.TrimSpace(p.APIKey) != "" || p.APIKeyEnc == "" {
			continue
		}
		key, err := openSecret(p.APIKeyEnc)
		if err != nil {
			Logf("config: provider %s 的 API Key 无法解密：%v", p.ID, err)
			SetStartupWarning("配置中的 API Key 无法解密（可能来自其他 Windows 用户/机器），请在设置里重新填写")
			// 保留密文：用户可能在原机器/原用户下还能恢复；下次保存不能把它抹掉。
			p.KeyLoaded = false
			continue
		}
		p.APIKey = key
		p.KeyLoaded = true
		// 明文已在内存，落盘时会重新加密；清掉旧密文可让“用户清空 Key”
		// 在 forDisk 里被正确识别为删除，而不是继续保留旧密文。
		p.APIKeyEnc = ""
	}
}

// PortableSecretsPresent 表示 config.json 里有 U 盘密码加密的 Key。
func PortableSecretsPresent() bool {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return current != nil && strings.TrimSpace(current.PortableSecrets) != ""
}

// PortableSecretsLocked 表示有 U 盘密钥，但本次启动还没输入密码。
func PortableSecretsLocked() bool {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return portableLocked
}

// PortablePasswordSet 表示本次运行已经拿到 U 盘密码（可安全落盘）。
func PortablePasswordSet() bool {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return portablePassword != ""
}

// UnlockPortableSecrets 用用户输入的密码解开 portable_secrets，并写回内存 Provider。
// 密码错误不会清空密文，用户可以继续重试。
func UnlockPortableSecrets(password string) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if current == nil {
		return errors.New("配置尚未加载")
	}
	if strings.TrimSpace(current.PortableSecrets) == "" {
		return errors.New("当前配置没有 U 盘密钥")
	}
	plain, err := openPortableSecrets(current.PortableSecrets, password)
	if err != nil {
		return err
	}
	var payload portableSecretsPayload
	if err := json.Unmarshal(plain, &payload); err != nil {
		return fmt.Errorf("U 盘密钥内容损坏：%w", err)
	}
	cp := current.Clone()
	for i := range cp.Providers {
		if k, ok := payload.Keys[cp.Providers[i].ID]; ok {
			cp.Providers[i].APIKey = k
			cp.Providers[i].KeyLoaded = true
		}
	}
	current = cp
	portablePassword = password
	portableLocked = false
	return nil
}

// SetPortablePassword 记住本次运行的 U 盘密码；随后 Save 会把内存里的 Key 加密落盘。
func SetPortablePassword(password string) error {
	if len([]rune(password)) < 8 {
		return errors.New("U 盘密码至少 8 个字符")
	}
	cfgMu.Lock()
	defer cfgMu.Unlock()
	portablePassword = password
	portableLocked = false
	return nil
}

// ClearPortableSecrets 用于“忘记密码”：清掉密文和内存里的 Key，让用户重新填写。
// 调用方随后应 Save 一次。
func ClearPortableSecrets() error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if current == nil {
		return errors.New("配置尚未加载")
	}
	cp := current.Clone()
	cp.PortableSecrets = ""
	for i := range cp.Providers {
		cp.Providers[i].APIKey = ""
		cp.Providers[i].APIKeyEnc = ""
		cp.Providers[i].KeyLoaded = false
	}
	current = cp
	portablePassword = ""
	portableLocked = false
	return nil
}

// portableSecretsPayload 是加密前的明文结构。用 provider ID 做 key，
// 这样以后增删接入方式不会因为顺序变化而串 Key。
type portableSecretsPayload struct {
	Version int               `json:"v"`
	Keys    map[string]string `json:"keys"`
}
