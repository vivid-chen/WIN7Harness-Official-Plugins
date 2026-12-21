package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"win7harness/internal/core"
)

func TestParseRuntimeVersionFormats(t *testing.T) {
	cases := map[string]string{
		"node v18.20.0":                      "18.20.0",
		"Python 3.11.4":                      "3.11.4",
		"go version go1.20.14 windows/amd64": "1.20.14",
		"v1.2":                               "1.2.0",
	}
	for in, want := range cases {
		v, ok := parseRuntimeVersion([]byte(in))
		if !ok || v.String() != want {
			t.Errorf("parseRuntimeVersion(%q)=%v ok=%v want %s", in, v, ok, want)
		}
	}
	if _, ok := parseRuntimeVersion([]byte("no version")); ok {
		t.Fatal("无版本输出不应解析成功")
	}
}

func TestRuntimeCheckerMissingAndLowVersion(t *testing.T) {
	missing := &RuntimeChecker{LookPath: func(string) (string, error) { return "", errors.New("not found") }}
	st := missing.Check([]RuntimeRequirement{{Command: "missing-runtime-xyz"}}, "")
	if len(st) != 1 || st[0].OK || !strings.Contains(st[0].Error, "缺少运行时") {
		t.Fatalf("missing=%+v", st)
	}

	c := &RuntimeChecker{
		LookPath: func(string) (string, error) { return "node.exe", nil },
		Run:      func(context.Context, string, ...string) ([]byte, error) { return []byte("v18.20.0"), nil },
	}
	st = c.Check([]RuntimeRequirement{{Command: "node", MinVersion: "18.0.0"}}, "")
	if len(st) != 1 || !st[0].OK || st[0].Version != "18.20.0" {
		t.Fatalf("ok status=%+v", st)
	}
	st = c.Check([]RuntimeRequirement{{Command: "node", MinVersion: "20.0.0"}}, "")
	if len(st) != 1 || st[0].OK || !strings.Contains(st[0].Error, "低于要求") {
		t.Fatalf("low status=%+v", st)
	}
}

func TestRuntimeCheckerTimeoutAndCache(t *testing.T) {
	timeout := &RuntimeChecker{
		Timeout:  20 * time.Millisecond,
		LookPath: func(string) (string, error) { return "slow.exe", nil },
		Run: func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	st := timeout.Check([]RuntimeRequirement{{Command: "slow"}}, "")
	if len(st) != 1 || st[0].OK || !strings.Contains(st[0].Error, "超时") {
		t.Fatalf("timeout=%+v", st)
	}

	var calls int32
	cached := &RuntimeChecker{
		LookPath: func(string) (string, error) { return "node.exe", nil },
		Run: func(context.Context, string, ...string) ([]byte, error) {
			atomic.AddInt32(&calls, 1)
			return []byte("v20.0.0"), nil
		},
	}
	reqs := []RuntimeRequirement{{Command: "node", MinVersion: "18.0.0"}}
	cached.Check(reqs, "")
	cached.Check(reqs, "")
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("runtime check should be cached, calls=%d", n)
	}
}

func TestRuntimeRelativeBundledAndEscape(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "bin", "node.exe"), []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := &RuntimeChecker{
		LookPath: func(string) (string, error) { return "", errors.New("should not use PATH") },
		Run:      func(context.Context, string, ...string) ([]byte, error) { return []byte("v20.0.0"), nil },
	}
	st := c.Check([]RuntimeRequirement{{Command: `bin\node.exe`, MinVersion: "18.0.0"}}, base)
	if len(st) != 1 || !st[0].OK || !st[0].Bundled || st[0].Version != "20.0.0" {
		t.Fatalf("bundled=%+v", st)
	}
	preview := c.Check([]RuntimeRequirement{{Command: `bin\node.exe`}}, "")
	if len(preview) != 1 || !preview[0].OK || !preview[0].Bundled {
		t.Fatalf("preview=%+v", preview)
	}
	escape := c.Check([]RuntimeRequirement{{Command: `..\evil.exe`}}, base)
	if len(escape) != 1 || escape[0].OK {
		t.Fatalf("escape=%+v", escape)
	}
	abs := c.Check([]RuntimeRequirement{{Command: `C:\Windows\System32\cmd.exe`}}, base)
	if len(abs) != 1 || abs[0].OK {
		t.Fatalf("absolute=%+v", abs)
	}
}

func TestRuntimeNoVersionNoMinimumIsFound(t *testing.T) {
	c := &RuntimeChecker{
		LookPath: func(string) (string, error) { return "tool.exe", nil },
		Run:      func(context.Context, string, ...string) ([]byte, error) { return []byte("no version here"), nil },
	}
	st := c.Check([]RuntimeRequirement{{Command: "tool"}}, "")
	if len(st) != 1 || !st[0].OK || st[0].Found != true {
		t.Fatalf("status=%+v", st)
	}
}

func runtimeManifestJSON(t *testing.T, id, version string, reqs []RuntimeRequirement) []byte {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal(testManifestJSON(id, version, nil), &m); err != nil {
		t.Fatal(err)
	}
	m["runtime"] = reqs
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func writeRuntimePluginManifest(t *testing.T, id, version string, reqs []RuntimeRequirement) {
	t.Helper()
	dir := VersionDir(id, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), runtimeManifestJSON(t, id, version, reqs), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallAndEnableRejectMissingRuntime(t *testing.T) {
	cfg := newTestConfig(t)
	zipPath := writeTestZip(t, []zipEntry{{
		name: ManifestFile,
		body: string(runtimeManifestJSON(t, "a-plugin", "1.0.0", []RuntimeRequirement{{Command: "missing-runtime-xyz"}})),
	}})
	if _, err := InstallLocal(zipPath, cfg, func(*core.Config) error { return nil }); err == nil || !strings.Contains(err.Error(), "运行时检测失败") {
		t.Fatalf("install err=%v", err)
	}

	cfg2 := newTestConfig(t)
	writeRuntimePluginManifest(t, "a-plugin", "1.0.0", []RuntimeRequirement{{Command: "missing-runtime-xyz"}})
	cfg2.Plugins = []core.PluginConfig{{ID: "a-plugin", Version: "1.0.0", Source: "local"}}
	saves := 0
	if err := SetEnabled(cfg2, "a-plugin", true, func(*core.Config) error { saves++; return nil }); err == nil || !strings.Contains(err.Error(), "运行时检测失败") {
		t.Fatalf("enable err=%v", err)
	}
	if saves != 0 || cfg2.Plugins[0].Enabled {
		t.Fatalf("should not enable: saves=%d cfg=%+v", saves, cfg2.Plugins)
	}
	if pv, err := PreviewInstalled(cfg2, "a-plugin"); err != nil || len(pv.RuntimeIssues) == 0 {
		t.Fatalf("preview pv=%+v err=%v", pv, err)
	}
}

func TestUpgradeRejectsMissingRuntime(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	installUpgradeDemo(t, cfg, upgradeZip(t, "demo-plugin", "1.0.0", nil, priv))
	v2manifest := runtimeManifestJSON(t, "demo-plugin", "2.0.0", []RuntimeRequirement{{Command: "missing-runtime-xyz"}})
	v2zip := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: string(v2manifest)},
		{name: SignatureFile, body: signatureJSON(t, v2manifest, priv)},
	})
	if _, err := UpgradeLocalWithOptions(v2zip, InstallOptions{RequireSignature: true}, cfg, func(*core.Config) error { return nil }); err == nil || !strings.Contains(err.Error(), "运行时检测失败") {
		t.Fatalf("upgrade err=%v", err)
	}
	if cfg.Plugins[0].Version != "1.0.0" {
		t.Fatalf("cfg=%+v", cfg.Plugins[0])
	}
}
