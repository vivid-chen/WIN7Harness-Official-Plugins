package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

// EnsureDirs 创建必要目录（数据目录、会话目录、工作目录）。
func EnsureDirs(c *Config) error {
	if strings.TrimSpace(c.WorkDir) != "" {
		if err := ValidateWorkDir(c.WorkDir); err != nil {
			return err
		}
	}
	for _, d := range []string{DataDir(), SessionsDir(), c.WorkDir} {
		if d == "" {
			continue
		}
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// EnsureWorkDir 创建工作目录（含多级）。
func EnsureWorkDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return errEmptyDir
	}
	if err := ValidateWorkDir(dir); err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o755)
}

// ValidateWorkDir 拒绝把程序目录/数据目录当工作区。
// 便携模式最容易踩：用户可能把 U 盘根目录或 X:\WIN7Harness 直接选成工作区，
// 模型随后就可能改到 exe、config 或会话文件。
func ValidateWorkDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errEmptyDir
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if isVolumeRoot(abs) {
		return fmt.Errorf("工作区不能是磁盘根目录：%s", abs)
	}
	protected := []struct {
		name string
		path string
	}{
		{"程序目录", ExeDir()},
		{"配置目录", DataDir()},
		{"本地数据目录", LocalDataDir()},
		{"会话目录", SessionsDir()},
	}
	for _, p := range protected {
		if strings.TrimSpace(p.path) == "" {
			continue
		}
		pa, err := filepath.Abs(p.path)
		if err != nil {
			continue
		}
		if samePath(abs, pa) {
			return fmt.Errorf("工作区不能是%s：%s", p.name, p.path)
		}
		rel, err := filepath.Rel(pa, abs)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("工作区不能放在%s里面：%s", p.name, p.path)
		}
		// 反向也要查：工作区可以“包含”保护目录。只查上面一层会放过
		// C:\Users\me 这类父目录，模型随后能改到 AppData 下的配置/会话。
		rel, err = filepath.Rel(abs, pa)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("工作区不能包含%s：%s", p.name, p.path)
		}
	}
	return nil
}

// isVolumeRoot 判断路径是否为卷根（C:\ 或 \\server\share\）。
func isVolumeRoot(p string) bool {
	vol := filepath.VolumeName(p)
	if vol == "" {
		return false
	}
	root := vol + string(filepath.Separator)
	return strings.EqualFold(filepath.Clean(p), filepath.Clean(root))
}

// Normalize 修正非法或空值，保证后续代码不会 nil/越界。
func (c *Config) Normalize() {
	if c.DiffPreview == "" {
		c.DiffPreview = "large"
	}
	for i := range c.Hooks {
		if c.Hooks[i].TimeoutSec <= 0 {
			c.Hooks[i].TimeoutSec = 30
		}
		if c.Hooks[i].TimeoutSec > 600 {
			c.Hooks[i].TimeoutSec = 600
		}
		if c.Hooks[i].Event == "" {
			c.Hooks[i].Event = "pre_tool"
		}
		if c.Hooks[i].Match == "" {
			c.Hooks[i].Match = "*"
		}
	}
	for i := range c.MCPServers {
		if c.MCPServers[i].Name == "" {
			c.MCPServers[i].Name = "mcp"
		}
	}
	if len(c.Providers) == 0 {
		c.Providers = PresetProviders()
	}
	if c.ActiveProvider < 0 || c.ActiveProvider >= len(c.Providers) {
		c.ActiveProvider = 0
	}
	for i := range c.Providers {
		p := &c.Providers[i]
		p.BaseURL = NormalizeBaseURL(p.BaseURL)
		if p.BaseURL != "" && !strings.HasPrefix(p.BaseURL, "http") {
			p.BaseURL = "http://" + p.BaseURL
		}
		if p.Name == "" {
			p.Name = p.ID
		}
		if strings.TrimSpace(p.Protocol) != "" {
			p.Protocol = NormalizeProtocol(p.Protocol)
		}
		p.Model = NormalizeModelID(p.BaseURL, p.Model)
	}
	c.Model = NormalizeModelID(c.Providers[c.ActiveProvider].BaseURL, c.Model)
	if c.Model == "" {
		c.Model = c.Providers[c.ActiveProvider].Model
	}
	if c.MaxTokens < 0 {
		c.MaxTokens = 0
	}
	if c.MaxSubTasks <= 0 {
		c.MaxSubTasks = 3
	}
	if c.MaxSubTasks > 8 {
		c.MaxSubTasks = 8
	}
	if c.MaxCost < 0 {
		c.MaxCost = 0
	}
	if c.BudgetTokens < 0 {
		c.BudgetTokens = 0
	}
	if c.MaxToolRounds < 0 {
		c.MaxToolRounds = 0
	}
	if c.ContextWindow < 0 {
		c.ContextWindow = 0
	}
	switch strings.ToLower(strings.TrimSpace(c.ToolProfile)) {
	case "full", "core", "plan":
		c.ToolProfile = strings.ToLower(strings.TrimSpace(c.ToolProfile))
	default:
		c.ToolProfile = "auto"
	}
	switch strings.ToLower(strings.TrimSpace(c.PromptCache)) {
	case "off", "anthropic", "auto":
		c.PromptCache = strings.ToLower(strings.TrimSpace(c.PromptCache))
	default:
		c.PromptCache = "auto"
	}
	switch strings.ToLower(strings.TrimSpace(c.ParamMode)) {
	case "chat", "engineering", "deep", "plan", "custom":
		c.ParamMode = strings.ToLower(strings.TrimSpace(c.ParamMode))
	default:
		c.ParamMode = ""
	}
	switch strings.ToLower(strings.TrimSpace(c.SandboxMode)) {
	case "restricted", "low":
		c.SandboxMode = strings.ToLower(strings.TrimSpace(c.SandboxMode))
	default:
		c.SandboxMode = "off"
	}
	if c.SubAgentTimeoutSec < 0 {
		c.SubAgentTimeoutSec = 0
	}
	// 禁用技能列表去空、去重（保留大小写，匹配时忽略大小写）。
	if len(c.DisabledSkills) > 0 {
		seen := map[string]bool{}
		out := c.DisabledSkills[:0]
		for _, n := range c.DisabledSkills {
			n = strings.TrimSpace(n)
			if n == "" {
				continue
			}
			key := strings.ToLower(n)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, n)
		}
		c.DisabledSkills = out
	}
	if c.TimeoutSec <= 0 {
		c.TimeoutSec = 300
	}
	if c.Temperature < 0 {
		c.Temperature = 0
	}
	if c.FontScale < 80 || c.FontScale > 200 {
		c.FontScale = 100
	}
	switch strings.ToLower(strings.TrimSpace(c.Theme)) {
	case "light":
		c.Theme = "light"
	case "hc", "high-contrast", "highcontrast", "contrast":
		c.Theme = "hc"
	default:
		c.Theme = "dark"
	}
	if c.RemotePort < 1024 || c.RemotePort > 65535 {
		c.RemotePort = 8765
	}
	if strings.TrimSpace(c.WorkDir) == "" {
		home, _ := os.UserHomeDir()
		c.WorkDir = filepath.Join(home, "WIN7Harness-Workspace")
	}
	if err := ValidateWorkDir(c.WorkDir); err != nil {
		home, _ := os.UserHomeDir()
		c.WorkDir = filepath.Join(home, "WIN7Harness-Workspace")
		SetStartupWarning("原工作区不可用（" + err.Error() + "），已改回 " + c.WorkDir)
	}
	c.normalizePlugins()
	c.normalizePluginIndex()
	c.Browser.Normalize()
}

// normalizePluginIndex 清理索引地址与私有源公钥；official 为保留 key_id。
func (c *Config) normalizePluginIndex() {
	c.PluginIndexURL = strings.TrimSpace(c.PluginIndexURL)
	if len(c.PluginIndexKeys) == 0 {
		c.PluginIndexKeys = nil
		return
	}
	seen := make(map[string]bool, len(c.PluginIndexKeys))
	out := make([]PluginIndexKey, 0, len(c.PluginIndexKeys))
	for _, k := range c.PluginIndexKeys {
		id := strings.TrimSpace(k.KeyID)
		pub := strings.TrimSpace(k.Pubkey)
		if id == "" || pub == "" || strings.EqualFold(id, "official") {
			continue
		}
		low := strings.ToLower(id)
		if seen[low] {
			continue
		}
		seen[low] = true
		k.KeyID = id
		k.Pubkey = pub
		out = append(out, k)
	}
	c.PluginIndexKeys = out
}

// normalizePlugins 清理插件记录：去掉空项、非法 ID 与重复 ID。
// 不自动启用任何插件，也不根据目录是否存在推断状态。
func (c *Config) normalizePlugins() {
	if len(c.Plugins) == 0 {
		c.Plugins = nil
		return
	}
	seen := make(map[string]bool, len(c.Plugins))
	out := make([]PluginConfig, 0, len(c.Plugins))
	for _, p := range c.Plugins {
		id := strings.TrimSpace(p.ID)
		version := strings.TrimSpace(p.Version)
		if id == "" || version == "" || !pluginIDPattern.MatchString(id) {
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		p.ID = id
		p.Version = version
		p.Previous = strings.TrimSpace(p.Previous)
		p.Source = strings.TrimSpace(p.Source)
		p.IndexURL = strings.TrimSpace(p.IndexURL)
		p.PreviousIndexURL = strings.TrimSpace(p.PreviousIndexURL)
		p.PubkeyFingerprint = strings.TrimSpace(p.PubkeyFingerprint)
		p.PreviousPubkeyFingerprint = strings.TrimSpace(p.PreviousPubkeyFingerprint)
		out = append(out, p)
	}
	c.Plugins = out
}

// BrowserEngines 是 BrowserConfig.Engine 的合法取值（顺序即错误提示顺序，见 ADR-005）。
// chromium109 只能显式选择；auto 的探测顺序保持现状（优先随包 WebView2）。
var BrowserEngines = []string{"auto", "webview2", "chromium109", "chrome", "edge", "cdp_url"}

// IsValidBrowserEngine 判断 engine 取值是否合法；空值等价 auto（配置里可省略）。
func IsValidBrowserEngine(engine string) bool {
	e := strings.ToLower(strings.TrimSpace(engine))
	if e == "" {
		return true
	}
	for _, v := range BrowserEngines {
		if e == v {
			return true
		}
	}
	return false
}

// NormalizeBrowserEngine 返回规范化后的 engine：非法或空值回落到 auto。
func NormalizeBrowserEngine(engine string) string {
	e := strings.ToLower(strings.TrimSpace(engine))
	if e == "" {
		return "auto"
	}
	for _, v := range BrowserEngines {
		if e == v {
			return e
		}
	}
	return "auto"
}

// ValidateEngine 校验 engine 取值，非法时返回列出全部合法取值的错误。
//
// Normalize 为了兼容旧配置会静默回落 auto；需要"拒绝而不是修正"的入口
// （设置页保存、外部调用方）用这个方法。空值视为合法（等价 auto）。
func (b *BrowserConfig) ValidateEngine() error {
	if IsValidBrowserEngine(b.Engine) {
		return nil
	}
	return fmt.Errorf("browser.engine=%q 不合法，可选值：%s",
		strings.TrimSpace(b.Engine), strings.Join(BrowserEngines, " | "))
}

// Normalize 规范化浏览器自动化配置，保证零值与非法输入安全回落。
func (b *BrowserConfig) Normalize() {
	b.Engine = NormalizeBrowserEngine(b.Engine)
	b.ExecutablePath = strings.TrimSpace(b.ExecutablePath)
	b.CDPURL = strings.TrimSpace(b.CDPURL)
	switch strings.ToLower(strings.TrimSpace(b.Mode)) {
	case "interactive":
		b.Mode = "interactive"
	default:
		b.Mode = "readonly"
	}
	if b.IdleTimeoutSec == 0 {
		b.IdleTimeoutSec = 300
	} else if b.IdleTimeoutSec < 60 {
		b.IdleTimeoutSec = 60
	} else if b.IdleTimeoutSec > 3600 {
		b.IdleTimeoutSec = 3600
	}
	b.ArtifactsDir = strings.TrimSpace(b.ArtifactsDir)
	// 空目录保持空值（由装配层推导 LocalDataDir 默认路径），
	// 避免把机器相关绝对路径持久化到配置 JSON。
	if b.ArtifactsRetentionDays == 0 {
		b.ArtifactsRetentionDays = 3
	}
	if len(b.AllowedHosts) > 0 {
		seen := make(map[string]bool, len(b.AllowedHosts))
		out := make([]string, 0, len(b.AllowedHosts))
		for _, h := range b.AllowedHosts {
			h = strings.TrimSpace(h)
			if h == "" {
				continue
			}
			key := strings.ToLower(h)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, h)
		}
		b.AllowedHosts = out
	}
	if len(b.AllowedLocalPaths) > 0 {
		seen := make(map[string]bool, len(b.AllowedLocalPaths))
		out := make([]string, 0, len(b.AllowedLocalPaths))
		for _, p := range b.AllowedLocalPaths {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			p = filepath.Clean(p)
			key := p
			if runtime.GOOS == "windows" {
				key = strings.ToLower(key)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
		b.AllowedLocalPaths = out
	}
}
