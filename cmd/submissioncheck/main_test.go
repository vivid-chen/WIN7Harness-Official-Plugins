package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"win7harness/pkg/plugin"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func manifestJSON(id, version string) []byte {
	return []byte(fmt.Sprintf(`{
  "schema_version": 1,
  "id": %q,
  "name": "测试插件",
  "version": %q,
  "description": "submissioncheck 测试插件",
  "author": "tester",
  "api_version": 1,
  "min_app_version": "1.0.0",
  "permissions": ["process.exec"],
  "mcp": {"command": ".\\server.exe", "args": [], "env": [], "cwd": "."},
  "tags": ["test"]
}`, id, version))
}

func signatureJSON(t *testing.T, manifest []byte, priv ed25519.PrivateKey) []byte {
	t.Helper()
	sum := sha256.Sum256(manifest)
	b, err := json.Marshal(map[string]interface{}{
		"schema_version":  1,
		"algo":            "ed25519",
		"manifest_sha256": hex.EncodeToString(sum[:]),
		"pubkey":          base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)),
		"signature":       base64.StdEncoding.EncodeToString(ed25519.Sign(priv, manifest)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// makeZip 生成一个插件 ZIP；sign=false 时不带签名。
func makeZip(t *testing.T, id, version string, priv ed25519.PrivateKey, sign bool) string {
	t.Helper()
	manifest := manifestJSON(id, version)
	p := filepath.Join(t.TempDir(), "plugin.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	add := func(name string, body []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	add(plugin.ManifestFile, manifest)
	if sign {
		add(plugin.SignatureFile, signatureJSON(t, manifest, priv))
	}
	add("server.exe", []byte("MZ"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func place(t *testing.T, root, dirID, dirVersion, zipPath string) {
	t.Helper()
	dir := filepath.Join(root, dirID, dirVersion)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(zipPath)), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func addSubmission(t *testing.T, root, id, version string, priv ed25519.PrivateKey, sign bool) {
	t.Helper()
	place(t, root, id, version, makeZip(t, id, version, priv, sign))
}

func indexVersion(t *testing.T, version string, pub ed25519.PublicKey) plugin.IndexVersion {
	t.Helper()
	return plugin.IndexVersion{
		Version:       version,
		MinAppVersion: "1.0.0",
		Download:      "https://example.com/plugins/test.zip",
		SHA256:        strings.Repeat("a", 64),
		AuthorPubkey:  base64.StdEncoding.EncodeToString(pub),
	}
}

func writeIndex(t *testing.T, dir string, versions map[string][]plugin.IndexVersion) string {
	t.Helper()
	idx := plugin.Index{SchemaVersion: 1}
	for id, vs := range versions {
		idx.Plugins = append(idx.Plugins, plugin.IndexPlugin{ID: id, Name: "测试插件", Versions: vs})
	}
	b, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "index.json")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckEmpty(t *testing.T) {
	dir := t.TempDir()
	rep, err := check(filepath.Join(dir, "subs"), filepath.Join(dir, "index.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK || len(rep.Submissions) != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestCheckValidNewPlugin(t *testing.T) {
	dir := t.TempDir()
	subs := filepath.Join(dir, "subs")
	pub, priv := testKey(t)
	addSubmission(t, subs, "demo-plugin", "1.1.0", priv, true)
	idx := writeIndex(t, dir, map[string][]plugin.IndexVersion{
		"demo-plugin": {indexVersion(t, "1.0.0", pub)},
	})

	rep, err := check(subs, idx, "")
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK || len(rep.Submissions) != 1 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	s := rep.Submissions[0]
	if s.Status != "ok" || s.ID != "demo-plugin" || s.Version != "1.1.0" {
		t.Fatalf("unexpected submission: %+v", s)
	}
	if !s.Verified || s.PubkeyFingerprint == "" || len(s.SHA256) != 64 || s.Size == 0 {
		t.Fatalf("missing archive facts: %+v", s)
	}
}

func TestCheckRejectsUnsigned(t *testing.T) {
	dir := t.TempDir()
	subs := filepath.Join(dir, "subs")
	_, priv := testKey(t)
	addSubmission(t, subs, "demo-plugin", "1.0.0", priv, false)

	rep, err := check(subs, filepath.Join(dir, "index.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK || rep.Submissions[0].Status != "error" {
		t.Fatalf("未签名提交应报错：%+v", rep.Submissions[0])
	}
}

func TestCheckRejectsDirMismatch(t *testing.T) {
	dir := t.TempDir()
	subs := filepath.Join(dir, "subs")
	_, priv := testKey(t)
	place(t, subs, "other-plugin", "9.9.9", makeZip(t, "demo-plugin", "1.0.0", priv, true))

	rep, err := check(subs, filepath.Join(dir, "index.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	msg := strings.Join(rep.Submissions[0].Errors, "\n")
	if rep.OK || !strings.Contains(msg, "目录 ID") || !strings.Contains(msg, "目录版本") {
		t.Fatalf("目录与清单不一致应报错：%+v", rep.Submissions[0])
	}
}

func TestCheckRejectsDuplicate(t *testing.T) {
	dir := t.TempDir()
	subs := filepath.Join(dir, "subs")
	_, priv := testKey(t)
	addSubmission(t, subs, "demo-plugin", "1.0.0", priv, true)
	place(t, subs, "copy-of-plugin", "1.0.0", makeZip(t, "demo-plugin", "1.0.0", priv, true))

	rep, err := check(subs, filepath.Join(dir, "index.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	var dup bool
	for _, s := range rep.Submissions {
		if strings.Contains(strings.Join(s.Errors, "\n"), "重复提交") {
			dup = true
		}
	}
	if rep.OK || !dup {
		t.Fatalf("重复提交应报错：%+v", rep.Submissions)
	}
}

func TestCheckRejectsPublisherChange(t *testing.T) {
	dir := t.TempDir()
	subs := filepath.Join(dir, "subs")
	oldPub, _ := testKey(t)
	_, newPriv := testKey(t)
	addSubmission(t, subs, "demo-plugin", "1.1.0", newPriv, true)
	idx := writeIndex(t, dir, map[string][]plugin.IndexVersion{
		"demo-plugin": {indexVersion(t, "1.0.0", oldPub)},
	})

	rep, err := check(subs, idx, "")
	if err != nil {
		t.Fatal(err)
	}
	s := rep.Submissions[0]
	if rep.OK || !s.PublisherChanged || !strings.Contains(strings.Join(s.Errors, "\n"), "发布者公钥变化") {
		t.Fatalf("发布者变化应报错：%+v", s)
	}
}

func TestCheckRejectsAlreadyPublished(t *testing.T) {
	dir := t.TempDir()
	subs := filepath.Join(dir, "subs")
	pub, priv := testKey(t)
	addSubmission(t, subs, "demo-plugin", "1.0.0", priv, true)
	idx := writeIndex(t, dir, map[string][]plugin.IndexVersion{
		"demo-plugin": {indexVersion(t, "1.0.0", pub)},
	})

	rep, err := check(subs, idx, "")
	if err != nil {
		t.Fatal(err)
	}
	s := rep.Submissions[0]
	if rep.OK || !s.AlreadyPublished {
		t.Fatalf("重复上架应报错：%+v", s)
	}
}

func TestCheckVerifiesIndexSignature(t *testing.T) {
	dir := t.TempDir()
	subs := filepath.Join(dir, "subs")
	authorPub, authorPriv := testKey(t)
	indexPub, indexPriv := testKey(t)
	addSubmission(t, subs, "demo-plugin", "1.1.0", authorPriv, true)
	idxPath := writeIndex(t, dir, map[string][]plugin.IndexVersion{
		"demo-plugin": {indexVersion(t, "1.0.0", authorPub)},
	})

	raw, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	sig, err := json.Marshal(plugin.IndexSignature{
		SchemaVersion: 1,
		KeyID:         plugin.OfficialIndexKeyID,
		IndexSHA256:   hex.EncodeToString(sum[:]),
		Signature:     base64.StdEncoding.EncodeToString(ed25519.Sign(indexPriv, raw)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, plugin.IndexSignatureFile), sig, 0o644); err != nil {
		t.Fatal(err)
	}
	keysPath := filepath.Join(dir, "index.keys")
	if err := os.WriteFile(keysPath, []byte(plugin.OfficialIndexKeyID+"="+base64.StdEncoding.EncodeToString(indexPub)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := check(subs, idxPath, keysPath)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.IndexChecked || rep.IndexKeyID != plugin.OfficialIndexKeyID {
		t.Fatalf("索引验签未生效：%+v", rep)
	}

	// 换一把不匹配的钥匙必须失败。
	otherPub, _ := testKey(t)
	if err := os.WriteFile(keysPath, []byte(plugin.OfficialIndexKeyID+"="+base64.StdEncoding.EncodeToString(otherPub)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := check(subs, idxPath, keysPath); err == nil {
		t.Fatal("错误索引公钥应验签失败")
	}
}
