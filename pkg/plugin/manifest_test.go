package plugin

import (
	"strings"
	"testing"

	"win7harness/internal/core"
)

func validManifestJSON() string {
	return `{
  "schema_version": 1,
  "id": "demo-plugin",
  "name": "Demo Plugin",
  "version": "1.2.3",
  "description": "demo",
  "author": "tester",
  "api_version": 1,
  "min_app_version": "1.0.0",
  "permissions": ["process.exec", "fs.read"],
  "mcp": {"command": "node", "args": ["server.js"], "env": ["DEMO=1"]},
  "tags": ["demo"]
}`
}

func TestParseManifestValid(t *testing.T) {
	m, err := ParseManifest([]byte(validManifestJSON()))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if m.ID != "demo-plugin" || m.Version != "1.2.3" || len(m.Permissions) != 2 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	spec := m.ToMCPServer()
	if spec.Name != "plugin_demo-plugin" || spec.Command != "node" || !spec.Enabled {
		t.Fatalf("unexpected spec: %+v", spec)
	}
}

func TestParseManifestRejectsUnknownField(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"tags": ["demo"]`, `"tags": ["demo"], "extra": true`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("未知字段应被拒绝")
	}
}

func TestParseManifestRejectsBadID(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"demo-plugin"`, `"Demo Plugin"`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("非法 id 应被拒绝")
	}
}

func TestParseManifestRejectsBadVersion(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"version": "1.2.3"`, `"version": "one"`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("非法版本应被拒绝")
	}
}

func TestParseManifestRejectsMinAppTooHigh(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"min_app_version": "1.0.0"`, `"min_app_version": "99.0.0"`, 1)
	_, err := ParseManifest([]byte(bad))
	if err == nil || !strings.Contains(err.Error(), "要求 WIN7 Harness") {
		t.Fatalf("应拒绝过高 min_app_version，got %v", err)
	}
}

func TestParseManifestRejectsUnknownPermission(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"process.exec"`, `"root"`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("未知权限应被拒绝")
	}
}

func TestValidateRejectsPathEscape(t *testing.T) {
	dir := t.TempDir()
	bad := strings.Replace(validManifestJSON(), `"command": "node"`, `"command": "../evil.exe"`, 1)
	m, err := ParseManifest([]byte(bad))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := m.Validate(dir); err == nil {
		t.Fatal("相对命令逃逸应被拒绝")
	}
}

func TestValidateRejectsCwdEscape(t *testing.T) {
	dir := t.TempDir()
	bad := strings.Replace(validManifestJSON(), `"mcp": {"command": "node", "args": ["server.js"], "env": ["DEMO=1"]}`,
		`"mcp": {"command": "node", "args": ["server.js"], "cwd": "../..", "env": ["DEMO=1"]}`, 1)
	m, err := ParseManifest([]byte(bad))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := m.Validate(dir); err == nil {
		t.Fatal("cwd 逃逸应被拒绝")
	}
}

func TestValidateRejectsAbsoluteCommand(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"command": "node"`, `"command": "C:\\\\Windows\\\\system32\\\\cmd.exe"`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("绝对路径命令应被拒绝")
	}
}

func TestValidateRejectsForbiddenEnv(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"env": ["DEMO=1"]`, `"env": ["PATH=C:\\evil"]`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("覆盖 PATH 应被拒绝")
	}
}

func TestPermissionLabel(t *testing.T) {
	if PermissionLabel("fs.write") == "fs.write" {
		t.Fatal("权限应有中文说明")
	}
}

func TestManifestAcceptsServiceAndSettings(t *testing.T) {
	raw := strings.Replace(validManifestJSON(), `"tags": ["demo"]`, `"tags": ["demo"],
  "provides": ["audio.transcribe"],
  "settings": [
    {"key": "base_url", "label": "服务地址", "type": "string", "default": "https://api.siliconflow.cn/v1"},
    {"key": "api_key", "label": "API Key", "type": "secret", "required": true},
    {"key": "model", "label": "模型", "type": "enum", "enum": ["FunAudioLLM/SenseVoiceSmall", "whisper-1"], "default": "FunAudioLLM/SenseVoiceSmall"}
  ]`, 1)
	m, err := ParseManifest([]byte(raw))
	if err != nil {
		t.Fatalf("带服务与设置的清单应通过：%v", err)
	}
	if len(m.Provides) != 1 || m.Provides[0] != "audio.transcribe" {
		t.Fatalf("provides=%v", m.Provides)
	}
	if len(m.Settings) != 3 || m.Settings[1].Type != "secret" || !m.Settings[1].Required {
		t.Fatalf("settings=%+v", m.Settings)
	}
}

func TestManifestRejectsUnknownService(t *testing.T) {
	bad := strings.Replace(validManifestJSON(), `"tags": ["demo"]`, `"tags": ["demo"], "provides": ["audio.nope"]`, 1)
	if _, err := ParseManifest([]byte(bad)); err == nil {
		t.Fatal("未知服务应被拒绝")
	}
}

func TestManifestRejectsBadSettings(t *testing.T) {
	cases := []struct{ name, settings string }{
		{"secret default", `[{"key":"k","label":"K","type":"secret","default":"x"}]`},
		{"unknown type", `[{"key":"k","label":"K","type":"file"}]`},
		{"duplicate key", `[{"key":"k","label":"K","type":"string"},{"key":"k","label":"K2","type":"string"}]`},
		{"enum default missing", `[{"key":"k","label":"K","type":"enum","enum":["a"],"default":"b"}]`},
		{"enum no options", `[{"key":"k","label":"K","type":"enum"}]`},
		{"enum on string", `[{"key":"k","label":"K","type":"string","enum":["a"]}]`},
		{"missing label", `[{"key":"k","type":"string"}]`},
		{"bad key", `[{"key":"K-1","label":"K","type":"string"}]`},
	}
	for _, tc := range cases {
		raw := strings.Replace(validManifestJSON(), `"tags": ["demo"]`, `"tags": ["demo"], "settings": `+tc.settings, 1)
		if _, err := ParseManifest([]byte(raw)); err == nil {
			t.Errorf("%s：应被拒绝", tc.name)
		}
	}
}

func TestManifestAcceptsCurrentVersionMinimum(t *testing.T) {
	// 防止 core.Version 升级后默认示例失效。
	bad := strings.Replace(validManifestJSON(), `"min_app_version": "1.0.0"`,
		`"min_app_version": "`+core.Version+`"`, 1)
	if _, err := ParseManifest([]byte(bad)); err != nil {
		t.Fatalf("当前版本应被接受：%v", err)
	}
}
