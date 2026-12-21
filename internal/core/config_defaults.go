package core

import (
	"os"
	"path/filepath"
	"strings"
)

// Clone 返回配置的深拷贝。配置一旦发布到 current，就不再原地修改：
// UI 持有自己的副本，Get() 返回只读快照，避免工具 goroutine 与设置页并发读写。
func (c *Config) Clone() *Config {
	if c == nil {
		return nil
	}
	cp := *c
	cp.Providers = make([]Provider, len(c.Providers))
	for i, p := range c.Providers {
		p.Models = append([]string(nil), p.Models...)
		if p.ModelCaps != nil {
			caps := make(map[string]ModelCapabilities, len(p.ModelCaps))
			for k, v := range p.ModelCaps {
				caps[k] = v
			}
			p.ModelCaps = caps
		}
		cp.Providers[i] = p
	}
	cp.RecentDirs = append([]string(nil), c.RecentDirs...)
	cp.DisabledSkills = append([]string(nil), c.DisabledSkills...)
	cp.PermRules = append([]string(nil), c.PermRules...)
	cp.PermDirs = append([]string(nil), c.PermDirs...)
	cp.TrustedUNC = append([]string(nil), c.TrustedUNC...)
	if c.KeyBindings != nil {
		cp.KeyBindings = make(map[string]string, len(c.KeyBindings))
		for k, v := range c.KeyBindings {
			cp.KeyBindings[k] = v
		}
	}
	cp.Hooks = append([]Hook(nil), c.Hooks...)
	cp.Plugins = append([]PluginConfig(nil), c.Plugins...)
	cp.PluginIndexKeys = append([]PluginIndexKey(nil), c.PluginIndexKeys...)
	cp.Browser.AllowedHosts = append([]string(nil), c.Browser.AllowedHosts...)
	cp.Browser.AllowedLocalPaths = append([]string(nil), c.Browser.AllowedLocalPaths...)
	cp.MCPServers = make([]MCPServer, len(c.MCPServers))
	for i, m := range c.MCPServers {
		m.Args = append([]string(nil), m.Args...)
		m.Env = append([]string(nil), m.Env...)
		m.Headers = append([]string(nil), m.Headers...)
		cp.MCPServers[i] = m
	}
	return &cp
}

// PublishConfig 把 UI 的配置副本发布成只读快照。调用方应只在 UI 线程调用。
func PublishConfig(c *Config) {
	if c == nil {
		return
	}
	cfgMu.Lock()
	current = c.Clone()
	cfgMu.Unlock()
}

// DefaultConfig 返回带预置端点的默认配置。
func DefaultConfig() *Config {
	wd := ""
	if st, err := os.Stat(filepath.Join(ExeDir(), "workspace")); err == nil && st.IsDir() {
		wd = filepath.Join(ExeDir(), "workspace")
	} else {
		home, _ := os.UserHomeDir()
		wd = filepath.Join(home, "WIN7Harness-Workspace")
	}
	providers := PresetProviders()
	return &Config{
		Version:       Version,
		PresetVersion: PresetVersion,
		Onboarded:     false,
		Providers:     providers,
		Model:         providers[0].Model,
		Temperature:   0.3,
		MaxTokens:     0,
		TimeoutSec:    300,
		SystemPrompt:  "",
		WorkDir:       wd,
		Theme:         "light",
		FontScale:     100,
		AutoApprove:   true,
		SendOnEnter:   true,
		CostBoard:     true,
		DiffPreview:   "large",
		// 新配置默认开启自动验证：改完代码先构建+测试，失败回灌给模型继续修。
		// 老配置没有该字段时仍按 off 处理，用户可在设置 → 外观里手动打开。
		VerifyMode:   "auto",
		ToolProfile:  "auto",
		PromptCache:  "auto",
		SandboxMode:  "restricted",
		UpdateSource: UpdateSourceGitHub,
		UpdateRepo:   DefaultUpdateRepo,
		KeyBindings:  DefaultKeyBindings(),
		ShowThinking: true,
		// 8 千字符约等于 2 千 token，够放结论与关键证据，又不至于挤掉主对话的上下文
		SubTaskMaxChars: 8000,
		Browser: BrowserConfig{
			Engine:                 "auto",
			Mode:                   "readonly",
			IdleTimeoutSec:         300,
			ArtifactsRetentionDays: 3,
		},
	}
}

// PresetProviders 只保留“接入方式”，不内置任何厂商或模型名。
//
// 设计约束（v1.32）：
//   - 应用只承诺兼容 OpenAI Chat Completions 协议；
//   - 模型 ID 一律由用户填写，或点“拉取模型”从端点 /models 动态获取；
//   - APIKey 一律留空，绝不内置任何真实密钥。
func PresetProviders() []Provider {
	return []Provider{
		{
			ID:      "opencode-go",
			Name:    "OpenCode Go / Go Plus",
			BaseURL: OpenCodeGoBaseURL,
		},
		{
			ID:   "custom",
			Name: "自定义 OpenAI 兼容端点",
		},
		{
			ID:      "local",
			Name:    "本地模型（Ollama / LM Studio / vLLM）",
			BaseURL: "http://127.0.0.1:11434/v1",
			Local:   true,
			NoAuth:  true,
		},
	}
}

// IsOpenCodeGo 判断端点是否 OpenCode Go 套餐（含新旧两个控制台域名）。
func IsOpenCodeGo(baseURL string) bool {
	u := strings.ToLower(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	return strings.Contains(u, "opencode.ai/zen/go") || strings.Contains(u, "opencode.ai/inference/go")
}

// NormalizeBaseURL 做一层协议兼容修剪：
//   - 去掉末尾斜杠；
//   - OpenCode Go 只填到 /zen/go 或 /inference/go 时补 /v1；
//   - 用户直接粘完整 /chat/completions 地址时保留（客户端会原样使用）。
func NormalizeBaseURL(raw string) string {
	u := strings.TrimRight(strings.TrimSpace(raw), "/")
	if u == "" {
		return ""
	}
	lower := strings.ToLower(u)
	if IsOpenCodeGo(u) && !strings.HasSuffix(lower, "/v1") && !strings.HasSuffix(lower, "/chat/completions") {
		u += "/v1"
	}
	return u
}

// NormalizeModelID 让从 OpenCode 配置里粘来的 "opencode-go/模型ID" 也能直接用。
// 只对 OpenCode Go 端点生效，避免误伤自定义网关的命名空间。
func NormalizeModelID(baseURL, model string) string {
	m := strings.TrimSpace(model)
	if m == "" || !IsOpenCodeGo(baseURL) {
		return m
	}
	if strings.HasPrefix(strings.ToLower(m), "opencode-go/") {
		return strings.TrimSpace(m[len("opencode-go/"):])
	}
	return m
}
