package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"win7harness/internal/core"
)

func installDemo(t *testing.T) (*core.Config, *Installed) {
	t.Helper()
	cfg := newTestConfig(t)
	inst, err := InstallLocal(validZip(t), cfg, func(*core.Config) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	return cfg, inst
}

func TestSetEnabledAndEnabledSpecs(t *testing.T) {
	cfg, _ := installDemo(t)
	saves := 0
	if err := SetEnabled(cfg, "demo-plugin", true, func(*core.Config) error { saves++; return nil }); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if saves != 1 || !cfg.Plugins[0].Enabled {
		t.Fatalf("启用状态未保存：saves=%d cfg=%+v", saves, cfg.Plugins)
	}
	specs, warnings := EnabledSpecs(cfg)
	if len(warnings) != 0 || len(specs) != 1 {
		t.Fatalf("specs=%+v warnings=%v", specs, warnings)
	}
	if specs[0].Name != "plugin_demo-plugin" || specs[0].Dir == "" {
		t.Fatalf("unexpected spec: %+v", specs[0])
	}
}

func TestMCPSpecResolvesRelativeCommand(t *testing.T) {
	cfg, inst := installDemo(t)
	// 改写清单，使用插件目录内相对命令。
	manifest := `{
  "schema_version": 1, "id": "demo-plugin", "name": "Demo", "version": "1.2.3",
  "description": "demo", "author": "tester", "api_version": 1, "min_app_version": "1.0.0",
  "permissions": ["process.exec"],
  "mcp": {"command": "./bin/demo.exe"}
}`
	if err := os.WriteFile(filepath.Join(inst.Dir, ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(inst.Dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inst.Dir, "bin", "demo.exe"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec, err := MCPSpec(cfg.Plugins[0])
	if err != nil {
		t.Fatalf("MCPSpec: %v", err)
	}
	want := filepath.Join(inst.Dir, "bin", "demo.exe")
	if filepath.Clean(spec.Command) != filepath.Clean(want) {
		t.Fatalf("command=%s want %s", spec.Command, want)
	}
	if filepath.Clean(spec.Dir) != filepath.Clean(inst.Dir) {
		t.Fatalf("dir=%s want %s", spec.Dir, inst.Dir)
	}
}

func TestEnabledSpecsSkipsMissingManifest(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Plugins = []core.PluginConfig{{ID: "gone", Version: "1.0.0", Enabled: true}}
	specs, warnings := EnabledSpecs(cfg)
	if len(specs) != 0 || len(warnings) != 1 {
		t.Fatalf("specs=%v warnings=%v", specs, warnings)
	}
}

func TestSetEnabledRejectsMissingManifestWhenEnabling(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Plugins = []core.PluginConfig{{ID: "gone", Version: "1.0.0"}}
	if err := SetEnabled(cfg, "gone", true, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("清单缺失时不应允许启用")
	}
}
