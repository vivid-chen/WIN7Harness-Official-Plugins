package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"win7harness/internal/core"
)

func testManifestJSON(id, version string, deps []Dependency) []byte {
	m := map[string]interface{}{
		"schema_version": 1, "id": id, "name": id, "version": version,
		"description": "test", "author": "tester", "api_version": 1,
		"min_app_version": "1.0.0", "permissions": []string{"process.exec"},
		"mcp": map[string]interface{}{"command": "node", "args": []string{"server.js"}},
	}
	if deps != nil {
		m["dependencies"] = deps
	}
	b, _ := json.Marshal(m)
	return b
}

func writeTestPluginManifest(t *testing.T, id, version string, deps []Dependency) {
	t.Helper()
	dir := VersionDir(id, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), testManifestJSON(id, version, deps), 0o644); err != nil {
		t.Fatal(err)
	}
}

func installTestPlugin(t *testing.T, cfg *core.Config, id, version string, enabled bool, deps []Dependency) {
	t.Helper()
	writeTestPluginManifest(t, id, version, deps)
	cfg.Plugins = append(cfg.Plugins, core.PluginConfig{
		ID: id, Version: version, Enabled: enabled, Source: "local",
	})
}

func TestCheckDependenciesMissingVersionDisabled(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "b-plugin", "1.0.0", true, nil)
	installTestPlugin(t, cfg, "a-plugin", "1.0.0", false, []Dependency{{ID: "b-plugin", Version: "^1.0"}})
	if issues := CheckDependencies(cfg, "a-plugin"); len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}

	// 版本不满足。
	writeTestPluginManifest(t, "a-plugin", "1.0.0", []Dependency{{ID: "b-plugin", Version: "^2.0"}})
	issues := CheckDependencies(cfg, "a-plugin")
	if !strings.Contains(strings.Join(issues, "；"), "不满足") {
		t.Fatalf("version issues=%v", issues)
	}

	// 依赖未启用。
	writeTestPluginManifest(t, "a-plugin", "1.0.0", []Dependency{{ID: "b-plugin", Version: "^1.0"}})
	cfg.Plugins[0].Enabled = false
	issues = CheckDependencies(cfg, "a-plugin")
	if !strings.Contains(strings.Join(issues, "；"), "未启用") {
		t.Fatalf("disabled issues=%v", issues)
	}

	// 依赖缺失。
	cfg.Plugins = cfg.Plugins[1:]
	issues = CheckDependencies(cfg, "a-plugin")
	if !strings.Contains(strings.Join(issues, "；"), "未安装") {
		t.Fatalf("missing issues=%v", issues)
	}
}

func TestCheckManifestDependenciesCrossSource(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "b-plugin", "1.0.0", true, nil)
	cfg.Plugins[0].IndexURL = "https://one.example/index.json"

	m, err := ParseManifest(testManifestJSON("a-plugin", "1.0.0", []Dependency{{ID: "b-plugin", Version: "^1.0"}}))
	if err != nil {
		t.Fatal(err)
	}
	issues := CheckManifestDependenciesFrom(cfg, m, "https://two.example/index.json")
	if !strings.Contains(strings.Join(issues, "；"), "来源索引不同") {
		t.Fatalf("cross-source issues=%v", issues)
	}
	issues = CheckManifestDependenciesFrom(cfg, m, "https://one.example/index.json/")
	if len(issues) != 0 {
		t.Fatalf("same source (trailing slash) should pass: %v", issues)
	}
	// 没有来源记录（本地/旧配置）时不误报。
	cfg.Plugins[0].IndexURL = ""
	if issues := CheckManifestDependenciesFrom(cfg, m, "https://two.example/index.json"); len(issues) != 0 {
		t.Fatalf("unknown dep source should not fail: %v", issues)
	}
}

func testDepIndex(plugins ...IndexPlugin) *Index {
	return &Index{SchemaVersion: 1, Plugins: plugins}
}

func testDepPlugin(id, version string, deps ...Dependency) IndexPlugin {
	return IndexPlugin{ID: id, Name: id, Versions: []IndexVersion{{
		Version: version, MinAppVersion: "1.0.0", Dependencies: deps,
	}}}
}

func TestPlanDependencyInstallOrder(t *testing.T) {
	cfg := newTestConfig(t)
	idx := testDepIndex(
		testDepPlugin("app", "1.0.0", Dependency{ID: "a-plugin", Version: "^1.0"}),
		testDepPlugin("a-plugin", "1.0.0", Dependency{ID: "b-plugin", Version: "^1.0"}),
		testDepPlugin("b-plugin", "1.0.0"),
	)
	plan := PlanDependencyInstall(cfg, idx, "app", "1.0.0", "https://one.example/index.json")
	if len(plan.Issues) != 0 {
		t.Fatalf("issues=%v", plan.Issues)
	}
	got := make([]string, 0, len(plan.Steps))
	for _, s := range plan.Steps {
		got = append(got, s.Action+":"+s.ID+"@"+s.Version)
	}
	want := []string{
		"install:b-plugin@1.0.0", "enable:b-plugin@1.0.0",
		"install:a-plugin@1.0.0", "enable:a-plugin@1.0.0",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("steps=%v want %v", got, want)
	}
}

func TestPlanDependencyInstallInstalledDisabledAndCrossSource(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "b-plugin", "1.0.0", false, nil)
	cfg.Plugins[0].IndexURL = "https://one.example/index.json"
	idx := testDepIndex(
		testDepPlugin("app", "1.0.0", Dependency{ID: "b-plugin", Version: "^1.0"}),
	)

	plan := PlanDependencyInstall(cfg, idx, "app", "1.0.0", "https://one.example/index.json")
	if len(plan.Issues) != 0 || len(plan.Steps) != 1 || plan.Steps[0].Action != DependencyEnableAction {
		t.Fatalf("plan=%+v", plan)
	}

	plan = PlanDependencyInstall(cfg, idx, "app", "1.0.0", "https://two.example/index.json")
	if !strings.Contains(strings.Join(plan.Issues, "；"), "来源索引不同") {
		t.Fatalf("cross-source issues=%v", plan.Issues)
	}
}

func TestPlanDependencyInstallCycleAndVersionConflict(t *testing.T) {
	cfg := newTestConfig(t)
	idx := testDepIndex(
		testDepPlugin("app", "1.0.0", Dependency{ID: "a-plugin", Version: "^1.0"}),
		testDepPlugin("a-plugin", "1.0.0", Dependency{ID: "b-plugin", Version: "^1.0"}),
		testDepPlugin("b-plugin", "1.0.0", Dependency{ID: "a-plugin", Version: "^1.0"}),
	)
	plan := PlanDependencyInstall(cfg, idx, "app", "1.0.0", "")
	if !strings.Contains(strings.Join(plan.Issues, "；"), "依赖循环") {
		t.Fatalf("cycle issues=%v", plan.Issues)
	}

	installTestPlugin(t, cfg, "b-plugin", "2.0.0", true, nil)
	idx = testDepIndex(
		testDepPlugin("app", "1.0.0", Dependency{ID: "b-plugin", Version: "^1.0"}),
	)
	plan = PlanDependencyInstall(cfg, idx, "app", "1.0.0", "")
	if !strings.Contains(strings.Join(plan.Issues, "；"), "不满足") {
		t.Fatalf("version issues=%v", plan.Issues)
	}

	cfg = newTestConfig(t)
	idx = testDepIndex(
		testDepPlugin("app", "1.0.0", Dependency{ID: "a-plugin", Version: "^1.0"}, Dependency{ID: "b-plugin", Version: "^1.0"}),
		testDepPlugin("a-plugin", "1.0.0", Dependency{ID: "c-plugin", Version: "^1.0"}),
		testDepPlugin("b-plugin", "1.0.0", Dependency{ID: "c-plugin", Version: "^2.0"}),
		IndexPlugin{ID: "c-plugin", Versions: []IndexVersion{{Version: "1.0.0"}, {Version: "2.0.0"}}},
	)
	plan = PlanDependencyInstall(cfg, idx, "app", "1.0.0", "")
	if !strings.Contains(strings.Join(plan.Issues, "；"), "约束冲突") {
		t.Fatalf("constraint conflict issues=%v", plan.Issues)
	}
}

func TestMCPSpecWasmUsesStdioHost(t *testing.T) {
	_ = newTestConfig(t)
	dir := VersionDir("wasm-plugin", "1.0.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]interface{}{
		"schema_version": 1, "id": "wasm-plugin", "name": "WASM", "version": "1.0.0",
		"description": "test", "author": "tester", "api_version": 1,
		"min_app_version": "1.0.0", "permissions": []string{"fs.read", "fs.write", "net.http"},
		"mcp": map[string]interface{}{"command": ".\\plugin.wasm", "args": []string{}, "env": []string{}, "cwd": ".", "http_hosts": []string{"127.0.0.1", "*.example.com"}},
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.wasm"), []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}, 0o644); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	spec, err := MCPSpecWithWorkspace(core.PluginConfig{ID: "wasm-plugin", Version: "1.0.0"}, workspace)
	if err != nil {
		t.Fatalf("MCPSpec: %v", err)
	}
	exe, _ := os.Executable()
	wantModule := filepath.Join(dir, "plugin.wasm")
	// module 路径必须在各 flag 之后（flag 包遇到首个非 flag 参数即停止解析）。
	wantArgs := []string{"--wasm-host", "--undo-dir=" + wasmUndoDirForPlugin("wasm-plugin"), "--workdir", workspace, "--allow-read", "--allow-write", "--allow-http", "--http-hosts", "127.0.0.1,*.example.com", wantModule}
	if spec.Command != exe || strings.Join(spec.Args, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Fatalf("spec=%+v exe=%q module=%q", spec, exe, wantModule)
	}

	// 声明 net.http 却没有域名白名单时必须拒绝。
	manifest["mcp"].(map[string]interface{})["http_hosts"] = []string{}
	raw, _ = json.Marshal(manifest)
	_ = os.WriteFile(filepath.Join(dir, ManifestFile), raw, 0o644)
	if _, err := MCPSpecWithWorkspace(core.PluginConfig{ID: "wasm-plugin", Version: "1.0.0"}, workspace); err == nil || !strings.Contains(err.Error(), "http_hosts") {
		t.Fatalf("missing http_hosts error=%v", err)
	}

	// WASM 插件支持 mcp.args / mcp.env：参数按 --guest-arg 透传，env 键按 --guest-env 透传，
	// 值只进入宿主进程环境（spec.Env），不出现在命令行参数里。
	manifest["mcp"].(map[string]interface{})["http_hosts"] = []string{"127.0.0.1"}
	manifest["mcp"].(map[string]interface{})["args"] = []string{"x", "a=b"}
	manifest["mcp"].(map[string]interface{})["env"] = []string{"FOO=bar", "BAZ=qux=1"}
	raw, _ = json.Marshal(manifest)
	_ = os.WriteFile(filepath.Join(dir, ManifestFile), raw, 0o644)
	spec, err = MCPSpecWithWorkspace(core.PluginConfig{ID: "wasm-plugin", Version: "1.0.0"}, workspace)
	if err != nil {
		t.Fatalf("WASM args/env MCPSpec: %v", err)
	}
	joined := strings.Join(spec.Args, "\x00")
	for _, want := range []string{"--guest-arg=x", "--guest-arg=a=b", "--guest-env=FOO", "--guest-env=BAZ"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args missing %q: %v", want, spec.Args)
		}
	}
	if spec.Args[len(spec.Args)-1] != wantModule {
		t.Fatalf("module path must be last arg: %v", spec.Args)
	}
	if joined := strings.Join(spec.Args, " "); strings.Contains(joined, "bar") || strings.Contains(joined, "qux") {
		t.Fatalf("env values leaked into command line: %v", spec.Args)
	}
	envJoined := strings.Join(spec.Env, "\x00")
	if !strings.Contains(envJoined, "FOO=bar") || !strings.Contains(envJoined, "BAZ=qux=1") {
		t.Fatalf("spec.Env missing guest env: %v", spec.Env)
	}
}

func TestCheckDependenciesCycle(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "a-plugin", "1.0.0", true, []Dependency{{ID: "b-plugin", Version: "^1.0"}})
	installTestPlugin(t, cfg, "b-plugin", "1.0.0", true, []Dependency{{ID: "a-plugin", Version: "^1.0"}})
	issues := CheckDependencies(cfg, "a-plugin")
	joined := strings.Join(issues, "；")
	if !strings.Contains(joined, "依赖循环") || !strings.Contains(joined, "a-plugin") || !strings.Contains(joined, "b-plugin") {
		t.Fatalf("cycle issues=%v", issues)
	}
}

func TestSetEnabledRejectsUnsatisfiedDependency(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "a-plugin", "1.0.0", false, []Dependency{{ID: "missing-plugin", Version: "*"}})
	saves := 0
	err := SetEnabled(cfg, "a-plugin", true, func(*core.Config) error { saves++; return nil })
	if err == nil || !strings.Contains(err.Error(), "依赖不满足") {
		t.Fatalf("err=%v", err)
	}
	if saves != 0 || cfg.Plugins[0].Enabled {
		t.Fatalf("不应保存/启用：saves=%d cfg=%+v", saves, cfg.Plugins)
	}
}

func TestUninstallRejectsDependent(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "b-plugin", "1.0.0", true, nil)
	installTestPlugin(t, cfg, "a-plugin", "1.0.0", false, []Dependency{{ID: "b-plugin", Version: "^1.0"}})
	saves := 0
	err := Uninstall(cfg, "b-plugin", func(*core.Config) error { saves++; return nil })
	if err == nil || !strings.Contains(err.Error(), "a-plugin") {
		t.Fatalf("err=%v", err)
	}
	if saves != 0 || len(cfg.Plugins) != 2 {
		t.Fatalf("uninstall should be rejected: saves=%d cfg=%+v", saves, cfg.Plugins)
	}
	if _, err := os.Stat(PluginDir("b-plugin")); err != nil {
		t.Fatalf("b-plugin dir should remain: %v", err)
	}
	if deps := Dependents(cfg, "b-plugin"); len(deps) != 1 || deps[0] != "a-plugin" {
		t.Fatalf("dependents=%v", deps)
	}
}

func TestInstallRejectsMissingDependency(t *testing.T) {
	cfg := newTestConfig(t)
	zipPath := writeTestZip(t, []zipEntry{{
		name: ManifestFile,
		body: string(testManifestJSON("a-plugin", "1.0.0", []Dependency{{ID: "missing-plugin", Version: "*"}})),
	}})
	_, err := InstallLocal(zipPath, cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "依赖不满足") {
		t.Fatalf("err=%v", err)
	}
	if len(cfg.Plugins) != 0 {
		t.Fatalf("cfg=%+v", cfg.Plugins)
	}
	if _, err := os.Stat(VersionDir("a-plugin", "1.0.0")); err == nil {
		t.Fatal("失败安装不应留下版本目录")
	}
}

func TestPreviewInstalledDependencyIssues(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "a-plugin", "1.0.0", false, []Dependency{{ID: "missing-plugin", Version: "*"}})
	pv, err := PreviewInstalled(cfg, "a-plugin")
	if err != nil {
		t.Fatalf("PreviewInstalled: %v", err)
	}
	if len(pv.DependencyIssues) == 0 {
		t.Fatal("预览应包含依赖问题")
	}
}

func TestPreviewArchiveWithConfigDependencyIssues(t *testing.T) {
	cfg := newTestConfig(t)
	zipPath := writeTestZip(t, []zipEntry{{
		name: ManifestFile,
		body: string(testManifestJSON("a-plugin", "1.0.0", []Dependency{{ID: "missing-plugin", Version: "*"}})),
	}})
	pv, err := PreviewArchiveWithConfig(zipPath, cfg)
	if err != nil {
		t.Fatalf("PreviewArchiveWithConfig: %v", err)
	}
	if len(pv.DependencyIssues) == 0 {
		t.Fatal("预览应包含依赖问题")
	}
}

func TestEnabledSpecsSkipsUnsatisfiedDependency(t *testing.T) {
	cfg := newTestConfig(t)
	installTestPlugin(t, cfg, "a-plugin", "1.0.0", true, []Dependency{{ID: "missing-plugin", Version: "*"}})
	specs, warnings := EnabledSpecs(cfg)
	if len(specs) != 0 || len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "；"), "依赖不满足") {
		t.Fatalf("specs=%v warnings=%v", specs, warnings)
	}
}

func TestManifestRejectsSelfDependency(t *testing.T) {
	raw := strings.Replace(validManifestJSON(), `"tags": ["demo"]`,
		`"tags": ["demo"], "dependencies": [{"id": "demo-plugin", "version": "*"}]`, 1)
	if _, err := ParseManifest([]byte(raw)); err == nil || !strings.Contains(err.Error(), "自身") {
		t.Fatalf("err=%v", err)
	}
}
