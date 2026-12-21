package plugin

import (
	"crypto/ed25519"
	"os"
	"strings"
	"testing"

	"win7harness/internal/core"
)

func upgradeZip(t *testing.T, id, version string, deps []Dependency, priv ed25519.PrivateKey) string {
	t.Helper()
	manifest := testManifestJSON(id, version, deps)
	return writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: string(manifest)},
		{name: SignatureFile, body: signatureJSON(t, manifest, priv)},
		{name: "server.js", body: "ok"},
	})
}

func installUpgradeDemo(t *testing.T, cfg *core.Config, zipPath string) *Installed {
	t.Helper()
	inst, err := InstallLocal(zipPath, cfg, func(*core.Config) error { return nil })
	if err != nil {
		t.Fatalf("InstallLocal: %v", err)
	}
	return inst
}

func TestUpgradeAndRollback(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	v1 := upgradeZip(t, "demo-plugin", "1.0.0", nil, priv)
	installUpgradeDemo(t, cfg, v1)
	cfg.Plugins[0].Enabled = true
	cfg.Plugins[0].IndexURL = "https://old.example/index.json"

	v2 := upgradeZip(t, "demo-plugin", "2.0.0", nil, priv)
	inst, err := UpgradeLocalWithOptions(v2, InstallOptions{Source: "registry", RequireSignature: true, IndexURL: "https://new.example/index.json"}, cfg, func(*core.Config) error { return nil })
	if err != nil {
		t.Fatalf("Upgrade: %v", err)
	}
	if inst.Manifest.Version != "2.0.0" {
		t.Fatalf("inst=%+v", inst.Manifest)
	}
	rec := cfg.Plugins[0]
	if rec.Version != "2.0.0" || rec.Previous != "1.0.0" || !rec.PreviousVerified || !rec.Enabled || !rec.Verified || rec.Source != "registry" {
		t.Fatalf("record=%+v", rec)
	}
	if rec.IndexURL != "https://new.example/index.json" || rec.PreviousIndexURL != "https://old.example/index.json" {
		t.Fatalf("index source not tracked: %+v", rec)
	}
	if _, err := os.Stat(VersionDir("demo-plugin", "1.0.0")); err != nil {
		t.Fatalf("旧版本目录应保留：%v", err)
	}

	rolled, err := Rollback(cfg, "demo-plugin", func(*core.Config) error { return nil })
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if rolled.Manifest.Version != "1.0.0" {
		t.Fatalf("rolled=%+v", rolled.Manifest)
	}
	rec = cfg.Plugins[0]
	if rec.Version != "1.0.0" || rec.Previous != "2.0.0" || !rec.Enabled || !rec.Verified {
		t.Fatalf("rolled record=%+v", rec)
	}
	if rec.IndexURL != "https://old.example/index.json" || rec.PreviousIndexURL != "https://new.example/index.json" {
		t.Fatalf("index source not restored: %+v", rec)
	}
	if _, err := ManifestFor(rec); err != nil {
		t.Fatalf("rolled manifest: %v", err)
	}
}

func TestUpgradeRejectsNotHigher(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	installUpgradeDemo(t, cfg, upgradeZip(t, "demo-plugin", "2.0.0", nil, priv))
	for _, version := range []string{"2.0.0", "1.0.0"} {
		_, err := UpgradeLocalWithOptions(upgradeZip(t, "demo-plugin", version, nil, priv),
			InstallOptions{RequireSignature: true}, cfg, func(*core.Config) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "版本未提升") {
			t.Fatalf("version=%s err=%v", version, err)
		}
	}
	if cfg.Plugins[0].Version != "2.0.0" {
		t.Fatalf("cfg=%+v", cfg.Plugins[0])
	}
}

func TestUpgradeRejectsPublisherChangeAndUnsigned(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv1 := testKey(t)
	installUpgradeDemo(t, cfg, upgradeZip(t, "demo-plugin", "1.0.0", nil, priv1))

	_, priv2 := testKey(t)
	_, err := UpgradeLocalWithOptions(upgradeZip(t, "demo-plugin", "2.0.0", nil, priv2),
		InstallOptions{RequireSignature: true}, cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "发布者变更") {
		t.Fatalf("publisher change err=%v", err)
	}

	unsigned := writeTestZip(t, []zipEntry{{
		name: ManifestFile,
		body: string(testManifestJSON("demo-plugin", "2.0.0", nil)),
	}})
	_, err = UpgradeLocalWithOptions(unsigned, InstallOptions{}, cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "降级信任") {
		t.Fatalf("unsigned err=%v", err)
	}
	if cfg.Plugins[0].Version != "1.0.0" {
		t.Fatalf("cfg=%+v", cfg.Plugins[0])
	}
}

func TestUpgradeRejectsMissingDependencyAndDependentRange(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	installUpgradeDemo(t, cfg, upgradeZip(t, "demo-plugin", "1.0.0", nil, priv))

	_, err := UpgradeLocalWithOptions(
		upgradeZip(t, "demo-plugin", "2.0.0", []Dependency{{ID: "missing-plugin", Version: "*"}}, priv),
		InstallOptions{RequireSignature: true}, cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "依赖不满足") {
		t.Fatalf("missing dep err=%v", err)
	}

	// dep-plugin v1 被 app-plugin 依赖 ^1.0；升级到 2.0 必须被依赖者范围拦住。
	cfg2 := newTestConfig(t)
	installUpgradeDemo(t, cfg2, upgradeZip(t, "dep-plugin", "1.0.0", nil, priv))
	cfg2.Plugins[0].Enabled = true
	installUpgradeDemo(t, cfg2, upgradeZip(t, "app-plugin", "1.0.0", []Dependency{{ID: "dep-plugin", Version: "^1.0"}}, priv))
	_, err = UpgradeLocalWithOptions(
		upgradeZip(t, "dep-plugin", "2.0.0", nil, priv),
		InstallOptions{RequireSignature: true}, cfg2, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "依赖者范围不满足") {
		t.Fatalf("dependent range err=%v", err)
	}
	if cfg2.Plugins[0].Version != "1.0.0" {
		t.Fatalf("dep should remain v1: %+v", cfg2.Plugins[0])
	}
}

func TestUpgradeKeepsOnlyCurrentAndPrevious(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	for _, v := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		if v == "1.0.0" {
			installUpgradeDemo(t, cfg, upgradeZip(t, "demo-plugin", v, nil, priv))
			continue
		}
		if _, err := UpgradeLocalWithOptions(upgradeZip(t, "demo-plugin", v, nil, priv),
			InstallOptions{RequireSignature: true}, cfg, func(*core.Config) error { return nil }); err != nil {
			t.Fatalf("upgrade %s: %v", v, err)
		}
	}
	if cfg.Plugins[0].Version != "3.0.0" || cfg.Plugins[0].Previous != "2.0.0" {
		t.Fatalf("record=%+v", cfg.Plugins[0])
	}
	if _, err := os.Stat(VersionDir("demo-plugin", "1.0.0")); err == nil {
		t.Fatal("更旧版本应被清理")
	}
	if _, err := os.Stat(VersionDir("demo-plugin", "2.0.0")); err != nil {
		t.Fatalf("上一版本应保留：%v", err)
	}
}

func TestRollbackRejectsMissingPrevious(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	installUpgradeDemo(t, cfg, upgradeZip(t, "demo-plugin", "1.0.0", nil, priv))
	if _, err := UpgradeLocalWithOptions(upgradeZip(t, "demo-plugin", "2.0.0", nil, priv),
		InstallOptions{RequireSignature: true}, cfg, func(*core.Config) error { return nil }); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if err := os.RemoveAll(VersionDir("demo-plugin", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := Rollback(cfg, "demo-plugin", func(*core.Config) error { return nil }); err == nil {
		t.Fatal("上一版本缺失时应拒绝回滚")
	}
	if cfg.Plugins[0].Version != "2.0.0" {
		t.Fatalf("cfg=%+v", cfg.Plugins[0])
	}
}
