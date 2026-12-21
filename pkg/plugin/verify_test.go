package plugin

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"win7harness/internal/core"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func signatureJSON(t *testing.T, manifest []byte, priv ed25519.PrivateKey) string {
	t.Helper()
	sum := sha256.Sum256(manifest)
	obj := map[string]interface{}{
		"schema_version":  1,
		"algo":            "ed25519",
		"manifest_sha256": hex.EncodeToString(sum[:]),
		"pubkey":          base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)),
		"signature":       base64.StdEncoding.EncodeToString(ed25519.Sign(priv, manifest)),
	}
	b, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func signedZip(t *testing.T, manifest string, priv ed25519.PrivateKey) string {
	t.Helper()
	return writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: manifest},
		{name: SignatureFile, body: signatureJSON(t, []byte(manifest), priv)},
		{name: "server.js", body: "ok"},
	})
}

func TestPreviewArchiveUnverified(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	p, err := PreviewArchive(validZip(t))
	if err != nil || p == nil {
		t.Fatalf("PreviewArchive: %v", err)
	}
	if p.Verified {
		t.Fatal("无签名包不应标记已验证")
	}
	if p.PermissionSummary != "可运行本地程序、可读取工作区文件" {
		t.Fatalf("summary=%q", p.PermissionSummary)
	}
	if !strings.Contains(p.Warning, "未验证来源") || !strings.Contains(p.Warning, "不是沙箱") {
		t.Fatalf("warning=%q", p.Warning)
	}
	if len(p.Permissions) != 2 || p.Permissions[0].Desc == "" {
		t.Fatalf("permissions=%+v", p.Permissions)
	}
	if _, err := os.Stat(PluginsDir()); err == nil {
		t.Fatal("预览不应创建插件目录")
	}
}

func TestPreviewArchiveVerified(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	pub, priv := testKey(t)
	manifest := validManifestJSON()
	p, err := PreviewArchive(signedZip(t, manifest, priv))
	if err != nil {
		t.Fatalf("PreviewArchive: %v", err)
	}
	if !p.Verified || p.PubkeyFingerprint != PublicKeyFingerprint(pub) {
		t.Fatalf("preview=%+v want fp=%s", p, PublicKeyFingerprint(pub))
	}
	if !strings.Contains(p.Warning, "整包") || !strings.Contains(p.Warning, "不是沙箱") {
		t.Fatalf("已签名预览必须说明整包未校验：%q", p.Warning)
	}
}

func TestPreviewArchiveRejectsTamperedManifest(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	_, priv := testKey(t)
	signed := validManifestJSON()
	modified := strings.Replace(signed, `"name": "Demo Plugin"`, `"name": "Evil Plugin"`, 1)
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: modified},
		{name: SignatureFile, body: signatureJSON(t, []byte(signed), priv)},
	})
	if _, err := PreviewArchive(p); err == nil {
		t.Fatal("清单被改后应验签失败")
	}
}

func TestInstallVerifiedAndPreviewInstalled(t *testing.T) {
	cfg := newTestConfig(t)
	pub, priv := testKey(t)
	manifest := validManifestJSON()
	zipPath := signedZip(t, manifest, priv)
	expected := base64.StdEncoding.EncodeToString(pub)
	inst, err := InstallLocalWithOptions(zipPath, InstallOptions{
		Source: "registry", ExpectedPubkey: expected, RequireSignature: true,
	}, cfg, func(*core.Config) error { return nil })
	if err != nil {
		t.Fatalf("InstallLocalWithOptions: %v", err)
	}
	if !inst.Verified || inst.PubkeyFingerprint != PublicKeyFingerprint(pub) {
		t.Fatalf("installed=%+v", inst)
	}
	if !cfg.Plugins[0].Verified || cfg.Plugins[0].Source != "registry" {
		t.Fatalf("config=%+v", cfg.Plugins[0])
	}
	pv, err := PreviewInstalled(cfg, "demo-plugin")
	if err != nil {
		t.Fatalf("PreviewInstalled: %v", err)
	}
	if !pv.Verified || pv.Warning == "" {
		t.Fatalf("preview=%+v", pv)
	}
}

func TestInstallRejectsWrongExpectedPubkey(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	otherPub, _ := testKey(t)
	zipPath := signedZip(t, validManifestJSON(), priv)
	_, err := InstallLocalWithOptions(zipPath, InstallOptions{
		ExpectedPubkey: base64.StdEncoding.EncodeToString(otherPub), RequireSignature: true,
	}, cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "公钥") {
		t.Fatalf("应拒绝公钥不一致：%v", err)
	}
	if len(cfg.Plugins) != 0 {
		t.Fatal("失败不应写配置")
	}
}

func TestInstallRejectsHashMismatch(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv := testKey(t)
	zipPath := signedZip(t, validManifestJSON(), priv)
	_, err := InstallLocalWithOptions(zipPath, InstallOptions{
		ExpectedSHA256: strings.Repeat("0", 64),
	}, cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "哈希不匹配") {
		t.Fatalf("应拒绝哈希不一致：%v", err)
	}
}

func TestInstallRequiresSignatureWhenAsked(t *testing.T) {
	cfg := newTestConfig(t)
	_, err := InstallLocalWithOptions(validZip(t), InstallOptions{RequireSignature: true},
		cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "缺少作者签名") {
		t.Fatalf("应要求签名：%v", err)
	}
}

func TestInstallRejectsBadSignature(t *testing.T) {
	cfg := newTestConfig(t)
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: SignatureFile, body: `{"schema_version":1,"algo":"ed25519","manifest_sha256":"x","pubkey":"bad","signature":"bad"}`},
	})
	if _, err := InstallLocal(p, cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("坏签名应被拒绝")
	}
}

func TestInstallDetectsPublisherChange(t *testing.T) {
	cfg := newTestConfig(t)
	_, priv1 := testKey(t)
	v1 := validManifestJSON()
	if _, err := InstallLocalWithOptions(signedZip(t, v1, priv1), InstallOptions{RequireSignature: true},
		cfg, func(*core.Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	_, priv2 := testKey(t)
	v2 := strings.Replace(v1, `"version": "1.2.3"`, `"version": "2.0.0"`, 1)
	_, err := InstallLocalWithOptions(signedZip(t, v2, priv2), InstallOptions{RequireSignature: true},
		cfg, func(*core.Config) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "发布者变更") {
		t.Fatalf("应检测发布者变更：%v", err)
	}
}

func TestPublicKeyFingerprintStable(t *testing.T) {
	pub, _ := testKey(t)
	fp := PublicKeyFingerprint(pub)
	if len(fp) != 16 {
		t.Fatalf("fingerprint=%q", fp)
	}
	if fp != PublicKeyFingerprint(pub) {
		t.Fatal("指纹应稳定")
	}
}
