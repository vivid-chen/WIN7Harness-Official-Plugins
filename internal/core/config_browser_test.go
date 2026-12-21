package core

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestBrowserConfigDefaultsCloneAndNormalize(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Browser.Enabled || cfg.Browser.IgnoreCertErrors {
		t.Fatal("浏览器自动化及忽略证书错误默认应关闭")
	}
	if cfg.Browser.Engine != "auto" || cfg.Browser.Mode != "readonly" || cfg.Browser.IdleTimeoutSec != 300 {
		t.Fatalf("unexpected default browser config: %+v", cfg.Browser)
	}
	if cfg.Browser.ArtifactsRetentionDays != 3 {
		t.Fatalf("ArtifactsRetentionDays=%d, want 3", cfg.Browser.ArtifactsRetentionDays)
	}

	cfg.Browser.AllowedHosts = []string{" oa.corp.local ", "", "OA.CORP.LOCAL", "*.corp.local"}
	cfg.Browser.IgnoreCertErrors = true
	cfg.Browser.Engine = "INVALID"
	cfg.Browser.Mode = "weird"
	cfg.Browser.IdleTimeoutSec = 10
	cfg.Browser.ArtifactsDir = "  custom/artifacts  "
	cfg.Browser.ArtifactsRetentionDays = 0
	cfg.Normalize()

	if cfg.Browser.Engine != "auto" {
		t.Fatalf("Engine=%q, want auto", cfg.Browser.Engine)
	}
	if cfg.Browser.Mode != "readonly" {
		t.Fatalf("Mode=%q, want readonly", cfg.Browser.Mode)
	}
	if cfg.Browser.IdleTimeoutSec != 60 {
		t.Fatalf("IdleTimeoutSec=%d, want 60", cfg.Browser.IdleTimeoutSec)
	}
	if len(cfg.Browser.AllowedHosts) != 2 || cfg.Browser.AllowedHosts[0] != "oa.corp.local" || cfg.Browser.AllowedHosts[1] != "*.corp.local" {
		t.Fatalf("AllowedHosts=%v", cfg.Browser.AllowedHosts)
	}
	if cfg.Browser.ArtifactsDir != "custom/artifacts" {
		t.Fatalf("ArtifactsDir=%q", cfg.Browser.ArtifactsDir)
	}
	if cfg.Browser.ArtifactsRetentionDays != 3 {
		t.Fatalf("0 应归一为默认 3 天，实际 %d", cfg.Browser.ArtifactsRetentionDays)
	}
	cfg.Browser.ArtifactsRetentionDays = -1
	cfg.Normalize()
	if cfg.Browser.ArtifactsRetentionDays != -1 {
		t.Fatalf("负数应表示不清理，实际 %d", cfg.Browser.ArtifactsRetentionDays)
	}

	cp := cfg.Clone()
	cp.Browser.AllowedHosts[0] = "mutated.local"
	if cfg.Browser.AllowedHosts[0] != "oa.corp.local" {
		t.Fatal("Clone() 未深拷贝 Browser.AllowedHosts")
	}

	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Config
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.Normalize()
	if len(decoded.Browser.AllowedHosts) != 2 || !decoded.Browser.IgnoreCertErrors {
		t.Fatalf("roundtrip AllowedHosts=%v IgnoreCertErrors=%v", decoded.Browser.AllowedHosts, decoded.Browser.IgnoreCertErrors)
	}
	if !strings.HasSuffix(BrowserProfileDir(), "browser-profile") {
		t.Fatalf("BrowserProfileDir=%q", BrowserProfileDir())
	}
}

func TestBrowserAllowedLocalPathsDefaultNormalizeCloneRoundTrip(t *testing.T) {
	def := DefaultConfig()
	if len(def.Browser.AllowedLocalPaths) != 0 {
		t.Fatalf("默认 AllowedLocalPaths 应为空，实际 %v", def.Browser.AllowedLocalPaths)
	}

	cfg := DefaultConfig()
	sep := string(filepath.Separator)
	cfg.Browser.AllowedLocalPaths = []string{
		"  " + filepath.Join("custom", "..", "artifacts") + sep + "." + "  ",
		"",
		"   ",
		filepath.Join("artifacts") + sep,
		filepath.Join("CaseDir") + sep + "child" + sep + "..",
		filepath.Join("casedir") + sep + "CHILD" + sep + "..",
	}
	cfg.Normalize()

	want := []string{"artifacts", "CaseDir"}
	if runtime.GOOS != "windows" {
		want = append(want, "casedir")
	}
	if !reflect.DeepEqual(cfg.Browser.AllowedLocalPaths, want) {
		t.Fatalf("Normalize AllowedLocalPaths=%v，期望 %v", cfg.Browser.AllowedLocalPaths, want)
	}

	cp := cfg.Clone()
	if len(cp.Browser.AllowedLocalPaths) == 0 {
		t.Fatal("Clone() 丢失 Browser.AllowedLocalPaths")
	}
	cp.Browser.AllowedLocalPaths[0] = "mutated"
	if !reflect.DeepEqual(cfg.Browser.AllowedLocalPaths, want) {
		t.Fatalf("Clone() 未深拷贝 Browser.AllowedLocalPaths：原值变为 %v", cfg.Browser.AllowedLocalPaths)
	}

	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Config
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.Normalize()
	if !reflect.DeepEqual(decoded.Browser.AllowedLocalPaths, want) {
		t.Fatalf("JSON roundtrip AllowedLocalPaths=%v，期望 %v", decoded.Browser.AllowedLocalPaths, want)
	}
}

func TestBrowserArtifactsDir(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WIN7HARNESS_HOME", root)

	def := BrowserArtifactsDir("")
	if def != filepath.Join(root, "browser-artifacts") {
		t.Fatalf("默认目录=%q，期望 %q", def, filepath.Join(root, "browser-artifacts"))
	}
	rel := BrowserArtifactsDir("custom/artifacts")
	if rel != filepath.Join(root, "custom", "artifacts") {
		t.Fatalf("相对目录=%q", rel)
	}
	abs := t.TempDir()
	if got := BrowserArtifactsDir(" " + abs + " "); got != abs {
		t.Fatalf("绝对目录=%q，期望 %q", got, abs)
	}
}
