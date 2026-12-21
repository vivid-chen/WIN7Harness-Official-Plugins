package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"win7harness/internal/core"
)

// withSettings 在已安装清单里插入 settings 声明。
func withSettings(t *testing.T, dir, base string) {
	t.Helper()
	raw := strings.Replace(base, `"mcp":`, `"settings": [
    {"key": "base_url", "label": "服务地址", "type": "string", "default": "https://api.example.com/v1"},
    {"key": "api_key", "label": "API Key", "type": "secret", "required": true}
  ], "mcp":`, 1)
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNativeSpecInjectsConfigFile(t *testing.T) {
	cfg, inst := installDemo(t)
	withSettings(t, inst.Dir, validManifestJSON())
	if err := core.SetPluginSettings(cfg, "demo-plugin", map[string]string{"api_key": "sk-test"}); err != nil {
		t.Fatal(err)
	}
	spec, err := MCPSpecWithWorkspace(cfg.Plugins[0], `C:\work`)
	if err != nil {
		t.Fatal(err)
	}
	want := PluginConfigEnv + "=" + PluginConfigPath("demo-plugin")
	found := false
	for _, kv := range spec.Env {
		if kv == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("env=%v 缺少 %s", spec.Env, want)
	}
	data, err := os.ReadFile(PluginConfigPath("demo-plugin"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["api_key"] != "sk-test" || got["base_url"] != "https://api.example.com/v1" {
		t.Fatalf("config=%v", got)
	}

	// 清单未声明的键不能写进插件配置文件。
	if err := core.SetPluginSettings(cfg, "demo-plugin", map[string]string{"other": "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := MCPSpecWithWorkspace(cfg.Plugins[0], `C:\work`); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(PluginConfigPath("demo-plugin"))
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["other"]; ok {
		t.Fatalf("未声明键被写入：%v", got)
	}
}

func TestWASMSpecPassesConfigFlag(t *testing.T) {
	cfg, inst := installWASMDemo(t)
	withSettings(t, inst.Dir, wasmDemoManifest)
	if err := core.SetPluginSettings(cfg, "demo-plugin", map[string]string{"api_key": "sk-wasm"}); err != nil {
		t.Fatal(err)
	}
	spec, err := MCPSpecWithWorkspace(cfg.Plugins[0], `C:\work`)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(spec.Args, " ")
	if !strings.Contains(joined, "--config") {
		t.Fatalf("args=%v 缺少 --config", spec.Args)
	}
	for _, kv := range spec.Env {
		if strings.HasPrefix(kv, PluginConfigEnv+"=") {
			t.Fatalf("WASM 不应通过环境变量传设置：%v", spec.Env)
		}
	}
}
