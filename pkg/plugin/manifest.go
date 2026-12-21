// Package plugin implements the WIN7 Harness tool-plugin package format.
//
// A plugin is a local ZIP containing a harness-plugin.json manifest and an MCP
// stdio server. The main process never loads plugin code in-process: it starts
// the plugin as a child process and talks to it over MCP.
package plugin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"win7harness/internal/core"
)

const (
	// ManifestFile 是插件 ZIP 根目录必须存在的清单文件名。
	ManifestFile = "harness-plugin.json"
	// SignatureFile 是作者签名的固定文件名（SPEC-006 使用）。
	SignatureFile = "plugin.sig.json"
	// SchemaVersion 是当前支持的清单结构版本。
	SchemaVersion = 1
	// APIVersion 是当前插件 API 版本。
	APIVersion = 1
	// MaxManifestBytes 防止解析超大清单。
	MaxManifestBytes = 1 << 20

	nameMax         = 64
	authorMax       = 64
	descMax         = 500
	tagCountMax     = 8
	tagLenMax       = 24
	homepageMax     = 300
	licenseMax      = 64
	depsMax         = 32
	runtimeMax      = 8
	permissionsMax  = 16
	providesMax     = 8
	settingsMax     = 32
	settingKeyMax   = 48
	settingLabelMax = 64
	settingHelpMax  = 200
	settingEnumMax  = 16
	settingValueMax = 1024
)

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
var servicePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(\.[a-z][a-z0-9]*){1,3}$`)
var settingKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// Dependency 一个插件间依赖。
type Dependency struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// RuntimeRequirement 插件运行需要的外部命令。
type RuntimeRequirement struct {
	Command    string `json:"command"`
	MinVersion string `json:"min_version,omitempty"`
}

// MCPDef 插件的 MCP stdio 启动定义。
type MCPDef struct {
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Env     []string `json:"env,omitempty"`
	Cwd     string   `json:"cwd,omitempty"`
	// HTTPHosts 是 WASM 插件 net.http 能力的域名白名单。
	HTTPHosts []string `json:"http_hosts,omitempty"`
}

// SettingField 是插件声明式设置表单的一个字段。
//
// 宿主按清单渲染表单并加密保存 secret；插件只通过约定通道读取自己声明过的键，
// 不能读取其他插件或应用的配置。
type SettingField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Type     string   `json:"type"` // string | secret | bool | enum | path
	Default  string   `json:"default,omitempty"`
	Required bool     `json:"required,omitempty"`
	Enum     []string `json:"enum,omitempty"`
	Help     string   `json:"help,omitempty"`
}

// Manifest 是 harness-plugin.json 的结构。
type Manifest struct {
	SchemaVersion int                  `json:"schema_version"`
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	Version       string               `json:"version"`
	Description   string               `json:"description"`
	Author        string               `json:"author"`
	Homepage      string               `json:"homepage,omitempty"`
	License       string               `json:"license,omitempty"`
	APIVersion    int                  `json:"api_version"`
	MinAppVersion string               `json:"min_app_version"`
	Permissions   []string             `json:"permissions"`
	Dependencies  []Dependency         `json:"dependencies,omitempty"`
	Runtime       []RuntimeRequirement `json:"runtime,omitempty"`
	MCP           MCPDef               `json:"mcp"`
	Tags          []string             `json:"tags,omitempty"`
	Provides      []string             `json:"provides,omitempty"`
	Settings      []SettingField       `json:"settings,omitempty"`
}

// permissions 是首版允许的权限白名单（插件规范已迁至官方插件仓库 zarakane1337-arch/WIN7Harness-Official-Plugins）。
var permissionSet = map[string]bool{
	"process.exec": true,
	"fs.read":      true,
	"fs.write":     true,
	"net.http":     true,
	"env.read":     true,
}

// PermissionLabel 返回权限的中文说明，供 UI 与测试共用。
func PermissionLabel(code string) string {
	switch code {
	case "process.exec":
		return "可运行本地程序"
	case "fs.read":
		return "可读取工作区文件"
	case "fs.write":
		return "可修改工作区文件"
	case "net.http":
		return "可访问网络"
	case "env.read":
		return "可读取环境变量"
	default:
		return code
	}
}

// ParseManifest 严格解析清单：未知字段、尾随内容、类型错误都拒绝。
func ParseManifest(data []byte) (*Manifest, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("清单为空")
	}
	if len(data) > MaxManifestBytes {
		return nil, fmt.Errorf("清单超过 %d 字节", MaxManifestBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("清单解析失败：%w", err)
	}
	// 拒绝尾随 JSON。
	var extra interface{}
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("清单存在多余内容")
	}
	if err := m.Validate(""); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate 校验清单字段。dir 非空时同时检查相对命令与 cwd 是否逃逸插件目录。
func (m *Manifest) Validate(dir string) error {
	if m == nil {
		return fmt.Errorf("清单为空")
	}
	if m.SchemaVersion != SchemaVersion {
		return fmt.Errorf("schema_version=%d 不受支持（期望 %d）", m.SchemaVersion, SchemaVersion)
	}
	if !idPattern.MatchString(strings.TrimSpace(m.ID)) {
		return fmt.Errorf("id 不合法：%q（需匹配 %s）", m.ID, idPattern.String())
	}
	if err := checkText("name", m.Name, nameMax, true); err != nil {
		return err
	}
	if err := checkText("description", m.Description, descMax, true); err != nil {
		return err
	}
	if err := checkText("author", m.Author, authorMax, true); err != nil {
		return err
	}
	if m.Homepage != "" {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(m.Homepage)), "https://") {
			return fmt.Errorf("homepage 必须是 https:// 地址")
		}
		if utf8.RuneCountInString(m.Homepage) > homepageMax {
			return fmt.Errorf("homepage 超过 %d 字符", homepageMax)
		}
	}
	if utf8.RuneCountInString(m.License) > licenseMax {
		return fmt.Errorf("license 超过 %d 字符", licenseMax)
	}
	v, err := parseSemver(m.Version)
	if err != nil {
		return fmt.Errorf("version：%w", err)
	}
	_ = v
	if m.APIVersion != APIVersion {
		return fmt.Errorf("api_version=%d 不受支持（期望 %d）", m.APIVersion, APIVersion)
	}
	minApp := strings.TrimSpace(m.MinAppVersion)
	if minApp == "" {
		return fmt.Errorf("min_app_version 不能为空")
	}
	if _, err := parseSemver(minApp); err != nil {
		return fmt.Errorf("min_app_version：%w", err)
	}
	if !AppVersionSatisfies(core.Version, minApp) {
		return fmt.Errorf("插件要求 WIN7 Harness >= %s，当前 %s", minApp, core.Version)
	}

	if len(m.Permissions) > permissionsMax {
		return fmt.Errorf("权限声明超过 %d 项", permissionsMax)
	}
	seenPerm := map[string]bool{}
	for _, p := range m.Permissions {
		p = strings.TrimSpace(p)
		if !permissionSet[p] {
			return fmt.Errorf("未知权限：%q", p)
		}
		if seenPerm[p] {
			return fmt.Errorf("权限重复：%q", p)
		}
		seenPerm[p] = true
	}

	if len(m.Dependencies) > depsMax {
		return fmt.Errorf("依赖超过 %d 项", depsMax)
	}
	seenDep := map[string]bool{}
	for _, d := range m.Dependencies {
		if !idPattern.MatchString(strings.TrimSpace(d.ID)) {
			return fmt.Errorf("依赖 id 不合法：%q", d.ID)
		}
		if strings.TrimSpace(d.ID) == strings.TrimSpace(m.ID) {
			return fmt.Errorf("依赖不能指向自身：%s", d.ID)
		}
		if seenDep[d.ID] {
			return fmt.Errorf("依赖重复：%q", d.ID)
		}
		seenDep[d.ID] = true
		if !isValidRange(d.Version) {
			return fmt.Errorf("依赖 %s 的版本范围不合法：%q", d.ID, d.Version)
		}
	}

	if len(m.Runtime) > runtimeMax {
		return fmt.Errorf("运行时声明超过 %d 项", runtimeMax)
	}
	for _, r := range m.Runtime {
		if strings.TrimSpace(r.Command) == "" {
			return fmt.Errorf("运行时 command 不能为空")
		}
		if strings.ContainsAny(r.Command, "\x00\r\n") {
			return fmt.Errorf("运行时 command 含非法字符")
		}
		if r.MinVersion != "" {
			if _, err := parseSemver(r.MinVersion); err != nil {
				return fmt.Errorf("运行时 %s 的 min_version：%w", r.Command, err)
			}
		}
	}

	if len(m.Tags) > tagCountMax {
		return fmt.Errorf("tags 超过 %d 个", tagCountMax)
	}
	for _, t := range m.Tags {
		t = strings.TrimSpace(t)
		if t == "" {
			return fmt.Errorf("tag 不能为空")
		}
		if utf8.RuneCountInString(t) > tagLenMax {
			return fmt.Errorf("tag 超过 %d 字符：%q", tagLenMax, t)
		}
	}

	if len(m.Provides) > providesMax {
		return fmt.Errorf("服务声明超过 %d 项", providesMax)
	}
	seenSvc := map[string]bool{}
	for _, s := range m.Provides {
		s = strings.TrimSpace(s)
		if !servicePattern.MatchString(s) {
			return fmt.Errorf("服务名不合法：%q", s)
		}
		if _, ok := LookupService(s); !ok {
			return fmt.Errorf("未知服务：%q", s)
		}
		if seenSvc[s] {
			return fmt.Errorf("服务重复：%q", s)
		}
		seenSvc[s] = true
	}

	if len(m.Settings) > settingsMax {
		return fmt.Errorf("设置字段超过 %d 项", settingsMax)
	}
	seenKey := map[string]bool{}
	for _, s := range m.Settings {
		key := strings.TrimSpace(s.Key)
		if !settingKeyPattern.MatchString(key) {
			return fmt.Errorf("设置键不合法：%q", key)
		}
		if seenKey[key] {
			return fmt.Errorf("设置键重复：%q", key)
		}
		seenKey[key] = true
		if err := checkText("settings.label", s.Label, settingLabelMax, true); err != nil {
			return err
		}
		if s.Help != "" {
			if err := checkText("settings.help", s.Help, settingHelpMax, false); err != nil {
				return err
			}
		}
		if len(s.Default) > settingValueMax {
			return fmt.Errorf("设置 %s 的默认值超过 %d 字节", key, settingValueMax)
		}
		if strings.ContainsRune(s.Default, 0) {
			return fmt.Errorf("设置 %s 的默认值含非法字符", key)
		}
		switch s.Type {
		case "string", "secret", "bool", "path":
			if len(s.Enum) > 0 {
				return fmt.Errorf("设置 %s：只有 enum 类型可以声明选项", key)
			}
		case "enum":
			if len(s.Enum) == 0 || len(s.Enum) > settingEnumMax {
				return fmt.Errorf("设置 %s：enum 需要 1–%d 个选项", key, settingEnumMax)
			}
			seenOpt := map[string]bool{}
			for _, o := range s.Enum {
				o = strings.TrimSpace(o)
				if o == "" {
					return fmt.Errorf("设置 %s：选项不能为空", key)
				}
				if len(o) > settingValueMax {
					return fmt.Errorf("设置 %s：选项超过 %d 字节", key, settingValueMax)
				}
				if seenOpt[o] {
					return fmt.Errorf("设置 %s：选项重复 %q", key, o)
				}
				seenOpt[o] = true
			}
			if s.Default != "" && !seenOpt[s.Default] {
				return fmt.Errorf("设置 %s：默认值 %q 不在选项中", key, s.Default)
			}
		default:
			return fmt.Errorf("设置 %s：未知类型 %q", key, s.Type)
		}
		if s.Type == "secret" && s.Default != "" {
			return fmt.Errorf("设置 %s：secret 不能有默认值", key)
		}
	}

	return m.validateMCP(dir)
}

// validHTTPHost 接受主机名、IP、localhost 和 *.example.com；拒绝裸 *。
func validHTTPHost(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	if h == "" || len(h) > 253 || strings.ContainsAny(h, "/\\:@?# \t\r\n") {
		return false
	}
	h = strings.TrimPrefix(h, "*.")
	if h == "" || h == "*" {
		return false
	}
	for _, part := range strings.Split(h, ".") {
		if part == "" || strings.HasPrefix(part, "-") || strings.HasSuffix(part, "-") {
			return false
		}
	}
	return true
}

func (m *Manifest) validateMCP(dir string) error {
	cmd := strings.TrimSpace(m.MCP.Command)
	if cmd == "" {
		return fmt.Errorf("mcp.command 不能为空")
	}
	if strings.ContainsAny(cmd, "\x00\r\n") {
		return fmt.Errorf("mcp.command 含非法字符")
	}
	if filepath.IsAbs(cmd) {
		return fmt.Errorf("mcp.command 不能是绝对路径：%s", cmd)
	}
	for _, a := range m.MCP.Args {
		if strings.ContainsRune(a, 0) {
			return fmt.Errorf("mcp.args 含非法字符")
		}
	}
	if len(m.MCP.Args) > 64 {
		return fmt.Errorf("mcp.args 超过 64 项")
	}
	seenEnv := map[string]bool{}
	for _, kv := range m.MCP.Env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("mcp.env 必须是 KEY=VALUE：%q", kv)
		}
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsAny(k, " \t") {
			return fmt.Errorf("mcp.env 键不合法：%q", k)
		}
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("mcp.env 值含非法字符")
		}
		if forbiddenEnv(k) {
			return fmt.Errorf("mcp.env 不能覆盖系统关键变量：%s", k)
		}
		if seenEnv[strings.ToUpper(k)] {
			return fmt.Errorf("mcp.env 键重复：%s", k)
		}
		seenEnv[strings.ToUpper(k)] = true
	}
	if len(m.MCP.Env) > 64 {
		return fmt.Errorf("mcp.env 超过 64 项")
	}
	if len(m.MCP.HTTPHosts) > 16 {
		return fmt.Errorf("mcp.http_hosts 超过 16 项")
	}
	seenHost := map[string]bool{}
	for _, h := range m.MCP.HTTPHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if !validHTTPHost(h) {
			return fmt.Errorf("mcp.http_hosts 含非法主机：%q", h)
		}
		if seenHost[h] {
			return fmt.Errorf("mcp.http_hosts 重复：%s", h)
		}
		seenHost[h] = true
	}
	cwd := strings.TrimSpace(m.MCP.Cwd)
	if cwd == "" {
		cwd = "."
	}
	if filepath.IsAbs(cwd) {
		return fmt.Errorf("mcp.cwd 不能是绝对路径：%s", cwd)
	}
	if dir != "" {
		base, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		if isRelativeCommand(cmd) {
			if err := ensureInside(base, cmd); err != nil {
				return fmt.Errorf("mcp.command：%w", err)
			}
		}
		if err := ensureInside(base, cwd); err != nil {
			return fmt.Errorf("mcp.cwd：%w", err)
		}
	}
	return nil
}

func isRelativeCommand(cmd string) bool {
	return strings.HasPrefix(cmd, "./") || strings.HasPrefix(cmd, ".\\") ||
		strings.HasPrefix(cmd, "../") || strings.HasPrefix(cmd, "..\\")
}

func ensureInside(base, rel string) error {
	target, err := filepath.Abs(filepath.Join(base, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	r, err := filepath.Rel(base, target)
	if err != nil {
		return err
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return fmt.Errorf("路径逃逸插件目录：%s", rel)
	}
	return nil
}

func forbiddenEnv(key string) bool {
	switch strings.ToUpper(strings.TrimSpace(key)) {
	case "PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT",
		"TEMP", "TMP", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
		"PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA",
		PluginConfigEnv:
		return true
	}
	return false
}

func checkText(field, value string, max int, required bool) error {
	value = strings.TrimSpace(value)
	if required && value == "" {
		return fmt.Errorf("%s 不能为空", field)
	}
	if utf8.RuneCountInString(value) > max {
		return fmt.Errorf("%s 超过 %d 字符", field, max)
	}
	if strings.ContainsAny(value, "\x00\r\n") {
		return fmt.Errorf("%s 含非法字符", field)
	}
	return nil
}

// MCPServerName 返回插件在 MCP 注册表中的保留服务名。
func MCPServerName(id string) string { return "plugin_" + id }

// ToMCPServer 把清单转换为 core.MCPServer（Enabled 由调用方决定）。
func (m *Manifest) ToMCPServer() core.MCPServer {
	env := make([]string, len(m.MCP.Env))
	copy(env, m.MCP.Env)
	args := make([]string, len(m.MCP.Args))
	copy(args, m.MCP.Args)
	return core.MCPServer{
		Name:    MCPServerName(m.ID),
		Command: m.MCP.Command,
		Args:    args,
		Env:     env,
		Enabled: true,
	}
}
