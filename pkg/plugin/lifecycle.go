package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"win7harness/internal/core"
)

// ManifestFor 读取某个安装版本的清单并做完整校验。
func ManifestFor(rec core.PluginConfig) (*Manifest, error) {
	id := strings.TrimSpace(rec.ID)
	version := strings.TrimSpace(rec.Version)
	if id == "" || version == "" {
		return nil, fmt.Errorf("插件记录不完整")
	}
	dir := VersionDir(id, version)
	data, err := os.ReadFile(ManifestPath(dir))
	if err != nil {
		return nil, fmt.Errorf("读取插件 %s 清单失败：%w", id, err)
	}
	m, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("插件 %s 清单无效：%w", id, err)
	}
	if m.ID != id || m.Version != version {
		return nil, fmt.Errorf("插件 %s 清单与配置记录不一致", id)
	}
	if err := m.Validate(dir); err != nil {
		return nil, fmt.Errorf("插件 %s 路径校验失败：%w", id, err)
	}
	return m, nil
}

// MCPSpec 把已安装且启用的插件转换为 MCP 启动配置。
// 相对命令会解析为插件目录内的绝对路径，并把 Dir 设为版本目录。
func MCPSpec(rec core.PluginConfig) (core.MCPServer, error) {
	workspace := ""
	if cfg := core.Get(); cfg != nil {
		workspace = strings.TrimSpace(cfg.WorkDir)
	}
	return MCPSpecWithWorkspace(rec, workspace)
}

// MCPSpecWithWorkspace 与 MCPSpec 相同，但显式指定 WASM 文件能力的工作区根。
func MCPSpecWithWorkspace(rec core.PluginConfig, workspace string) (core.MCPServer, error) {
	m, err := ManifestFor(rec)
	if err != nil {
		return core.MCPServer{}, err
	}
	root := VersionDir(m.ID, m.Version)
	cwd := strings.TrimSpace(m.MCP.Cwd)
	base := root
	if cwd != "" && cwd != "." {
		base = filepath.Join(root, filepath.FromSlash(cwd))
	}
	spec := m.ToMCPServer()
	spec.Dir = base
	cmd := strings.TrimSpace(spec.Command)
	if cmd != "" && !filepath.IsAbs(cmd) && (isRelativeCommand(cmd) || strings.ContainsAny(cmd, `/\`)) {
		spec.Command = filepath.Join(base, filepath.FromSlash(cmd))
	}
	confPath, err := writePluginConfig(rec, m)
	if err != nil {
		return core.MCPServer{}, err
	}
	if strings.HasSuffix(strings.ToLower(spec.Command), ".wasm") {
		guestArgs := append([]string(nil), spec.Args...)
		guestEnv := append([]string(nil), spec.Env...)
		exe, err := os.Executable()
		if err != nil {
			return core.MCPServer{}, fmt.Errorf("插件 %s：定位宿主程序失败：%w", m.ID, err)
		}
		wasmPath := spec.Command
		if !filepath.IsAbs(wasmPath) {
			wasmPath = filepath.Join(base, filepath.FromSlash(wasmPath))
		}
		spec.Command = exe
		// mcp.env 交给 wasm-host 子进程环境（命令只带键名，值不进命令行）；
		// 宿主只把 --guest-env 列出的键转发给 guest。
		spec.Env = guestEnv
		args := []string{"--wasm-host", "--undo-dir=" + wasmUndoDirForPlugin(m.ID)}
		for _, a := range guestArgs {
			args = append(args, "--guest-arg="+a)
		}
		for _, kv := range guestEnv {
			if k, _, ok := strings.Cut(kv, "="); ok && k != "" {
				args = append(args, "--guest-env="+k)
			}
		}
		read := hasPermission(m.Permissions, "fs.read") && capabilityGranted(rec, "fs.read")
		write := hasPermission(m.Permissions, "fs.write") && capabilityGranted(rec, "fs.write")
		httpOK := hasPermission(m.Permissions, "net.http") && capabilityGranted(rec, "net.http")
		if strings.TrimSpace(workspace) != "" && (read || write) {
			args = append(args, "--workdir", strings.TrimSpace(workspace))
		}
		if read {
			args = append(args, "--allow-read")
		}
		if write {
			args = append(args, "--allow-write")
		}
		if httpOK {
			if len(m.MCP.HTTPHosts) == 0 {
				return core.MCPServer{}, fmt.Errorf("插件 %s：声明 net.http 时必须提供 mcp.http_hosts", m.ID)
			}
			args = append(args, "--allow-http", "--http-hosts", strings.Join(m.MCP.HTTPHosts, ","))
		}
		if confPath != "" {
			// WASM 设置文件通过参数交给宿主读取，不暴露宿主进程环境。
			args = append(args, "--config", confPath)
		}
		// module 路径必须放在所有 flag 之后（flag 包在首个非 flag 参数处停止解析）。
		args = append(args, wasmPath)
		spec.Args = args
	} else if confPath != "" {
		spec.Env = append(spec.Env, "WIN7H_PLUGIN_CONFIG="+confPath)
	}
	return spec, nil
}

// wasmUndoDirForPlugin 是某个插件 wasm-host 进程的写前备份/undo 目录（固定路径，
// 父进程按同一路径读取 manifest 导入会话快照；宿主每次启动会清空旧内容）。
func wasmUndoDirForPlugin(id string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(id) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	name := b.String()
	if name == "" {
		name = "_"
	}
	return filepath.Join(core.LocalDataDir(), "wasm-write-backups", "undo-"+name)
}

func hasPermission(list []string, code string) bool {
	for _, p := range list {
		if strings.EqualFold(strings.TrimSpace(p), code) {
			return true
		}
	}
	return false
}

// SetEnabled 修改插件启用状态并保存；启用前校验清单可用。
func SetEnabled(cfg *core.Config, id string, enabled bool, save func(*core.Config) error) error {
	if cfg == nil || save == nil {
		return fmt.Errorf("插件状态失败：配置未加载")
	}
	id = strings.TrimSpace(id)
	idx := -1
	for i, p := range cfg.Plugins {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("插件 %s 未安装", id)
	}
	var consented []string
	if enabled {
		rec := cfg.Plugins[idx]
		m, err := ManifestFor(rec)
		if err != nil {
			return NewError(StageVerify, id, rec.Version, "enable", err)
		}
		if issues := CheckDependencies(cfg, id); len(issues) > 0 {
			return NewError(StageDeps, id, rec.Version, "enable", fmt.Errorf("%s", strings.Join(issues, "；")))
		}
		if issues := RuntimeIssues(NewRuntimeChecker().Check(m.Runtime, VersionDir(rec.ID, rec.Version))); len(issues) > 0 {
			return NewError(StageRuntime, id, rec.Version, "enable", fmt.Errorf("%s", strings.Join(issues, "；")))
		}
		// 启用确认弹窗已展示当前权限；启用成功后刷新权限快照。
		consented = append([]string(nil), m.Permissions...)
	}
	old := cfg.Plugins[idx].Enabled
	if old == enabled {
		return nil
	}
	cfg.Plugins[idx].Enabled = enabled
	if consented != nil {
		cfg.Plugins[idx].ConsentedPermissions = consented
	}
	if err := save(cfg); err != nil {
		cfg.Plugins[idx].Enabled = old
		return NewError(StageConfig, id, cfg.Plugins[idx].Version, "enable", err)
	}
	return nil
}

// Find 返回指定 ID 的插件记录。
func Find(cfg *core.Config, id string) (core.PluginConfig, bool) {
	if cfg == nil {
		return core.PluginConfig{}, false
	}
	id = strings.TrimSpace(id)
	for _, p := range cfg.Plugins {
		if p.ID == id {
			return p, true
		}
	}
	return core.PluginConfig{}, false
}

// EnabledSpecs 返回所有启用插件对应的 MCP 配置；单个插件失败不影响其他项。
func EnabledSpecs(cfg *core.Config) (specs []core.MCPServer, warnings []string) {
	if cfg == nil {
		return nil, nil
	}
	for _, p := range cfg.Plugins {
		if !p.Enabled {
			continue
		}
		if issues := CheckDependencies(cfg, p.ID); len(issues) > 0 {
			warnings = append(warnings, "插件 "+p.ID+" 依赖不满足："+strings.Join(issues, "；"))
			continue
		}
		spec, err := MCPSpec(p)
		if err != nil {
			warnings = append(warnings, err.Error())
			continue
		}
		specs = append(specs, spec)
	}
	return specs, warnings
}
