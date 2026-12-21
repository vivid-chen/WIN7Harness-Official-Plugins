package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"win7harness/internal/core"
)

const wasmDemoManifest = `{
  "schema_version": 1, "id": "demo-plugin", "name": "Demo WASM", "version": "1.2.3",
  "description": "demo", "author": "tester", "api_version": 1, "min_app_version": "1.0.0",
  "permissions": ["fs.read", "fs.write", "net.http"],
  "mcp": {"command": "plugin.wasm", "http_hosts": ["example.com"]}
}`

func installWASMDemo(t *testing.T) (*core.Config, *Installed) {
	t.Helper()
	cfg, inst := installDemo(t)
	if err := os.WriteFile(filepath.Join(inst.Dir, ManifestFile), []byte(wasmDemoManifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return cfg, inst
}

func TestCapabilityGrantsAndWASMSpec(t *testing.T) {
	cfg, _ := installWASMDemo(t)
	rec := cfg.Plugins[0]
	m, err := ManifestFor(rec)
	if err != nil {
		t.Fatal(err)
	}
	grants := CapabilityGrants(rec, m)
	if len(grants) != 3 {
		t.Fatalf("grants=%+v", grants)
	}
	for _, g := range grants {
		if !g.Granted {
			t.Fatalf("默认应全部授予：%+v", g)
		}
	}

	spec, err := MCPSpecWithWorkspace(rec, `C:\work`)
	if err != nil {
		t.Fatalf("MCPSpecWithWorkspace: %v", err)
	}
	joined := strings.Join(spec.Args, " ")
	for _, want := range []string{"--allow-read", "--allow-write", "--allow-http", "--http-hosts example.com", "--workdir"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("spec missing %q: %v", want, spec.Args)
		}
	}

	saves := 0
	if err := SetCapability(cfg, "demo-plugin", "fs.write", false, func(*core.Config) error {
		saves++
		return nil
	}); err != nil {
		t.Fatalf("SetCapability: %v", err)
	}
	if saves != 1 {
		t.Fatalf("save calls=%d", saves)
	}
	spec, err = MCPSpecWithWorkspace(cfg.Plugins[0], `C:\work`)
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(spec.Args, " ")
	if strings.Contains(joined, "--allow-write") {
		t.Fatalf("撤销后仍开放写能力：%v", spec.Args)
	}
	if !strings.Contains(joined, "--allow-read") {
		t.Fatalf("读能力不应被连带撤销：%v", spec.Args)
	}
	grants = CapabilityGrants(cfg.Plugins[0], m)
	for _, g := range grants {
		if g.Code == "fs.write" && g.Granted {
			t.Fatalf("fs.write 应已撤销：%+v", g)
		}
	}

	// 重新授予后恢复参数。
	if err := SetCapability(cfg, "demo-plugin", "fs.write", true, func(*core.Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	spec, err = MCPSpecWithWorkspace(cfg.Plugins[0], `C:\work`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(spec.Args, " "), "--allow-write") {
		t.Fatalf("重新授予未生效：%v", spec.Args)
	}
}

func TestSetCapabilityRejectsUnknownAndUndeclared(t *testing.T) {
	cfg, _ := installWASMDemo(t)
	save := func(*core.Config) error { return nil }
	if err := SetCapability(cfg, "demo-plugin", "process.exec", false, save); err == nil {
		t.Fatal("未声明的能力应被拒绝")
	}
	if err := SetCapability(cfg, "demo-plugin", "fs.delete", false, save); err == nil {
		t.Fatal("未知能力应被拒绝")
	}
	if err := SetCapability(cfg, "missing", "fs.read", false, save); err == nil {
		t.Fatal("未安装插件应被拒绝")
	}
}
