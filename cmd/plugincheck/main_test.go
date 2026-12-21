package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"win7harness/internal/core"
	"win7harness/pkg/plugin"
)

type testRegistry struct {
	dir      string
	options  options
	index    map[string]interface{}
	indexKey ed25519.PrivateKey
}

func buildTestRegistry(t *testing.T) *testRegistry {
	t.Helper()
	dir := t.TempDir()
	authorPub, authorPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	indexPub, indexPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := map[string]interface{}{
		"schema_version": 1, "id": "test-plugin", "name": "Test Plugin",
		"version": "1.0.0", "description": "test", "author": "tester",
		"api_version": 1, "min_app_version": "1.0.0",
		"permissions":  []string{"process.exec"},
		"dependencies": []interface{}{},
		"mcp":          map[string]interface{}{"command": "node", "args": []string{"server.js"}},
	}
	manifestRaw, _ := json.MarshalIndent(manifest, "", "  ")
	msum := sha256.Sum256(manifestRaw)
	sig := map[string]interface{}{
		"schema_version": 1, "algo": "ed25519",
		"manifest_sha256": hex.EncodeToString(msum[:]),
		"pubkey":          base64.StdEncoding.EncodeToString(authorPub),
		"signature":       base64.StdEncoding.EncodeToString(ed25519.Sign(authorPriv, manifestRaw)),
	}
	sigRaw, _ := json.MarshalIndent(sig, "", "  ")

	zipPath := filepath.Join(dir, "test-plugin-1.0.0.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	for _, e := range []struct {
		name string
		body []byte
	}{{"harness-plugin.json", manifestRaw}, {"plugin.sig.json", sigRaw}, {"server.js", []byte("ok")}} {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}
	zipBytes, _ := os.ReadFile(zipPath)
	zipSum := sha256.Sum256(zipBytes)

	index := map[string]interface{}{
		"schema_version": 1,
		"generated_at":   "2026-12-10T00:00:00Z",
		"plugins": []interface{}{map[string]interface{}{
			"id": "test-plugin", "name": "Test Plugin", "summary": "test",
			"author": "tester", "homepage": "https://example.com", "tags": []string{"test"},
			"versions": []interface{}{map[string]interface{}{
				"version": "1.0.0", "min_app_version": "1.0.0",
				"download": "https://example.com/test-plugin-1.0.0.zip",
				"sha256":   hex.EncodeToString(zipSum[:]), "size": len(zipBytes),
				"permissions": []string{"process.exec"}, "dependencies": []interface{}{},
				"author_pubkey": base64.StdEncoding.EncodeToString(authorPub),
				"published_at":  "2026-12-10T00:00:00Z",
			}},
		}},
	}
	indexRaw, _ := json.MarshalIndent(index, "", "  ")
	indexSig, err := signIndex(indexRaw, "test-index", indexPriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.json"), indexRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.sig.json"), indexSig, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "keys"), 0o755); err != nil {
		t.Fatal(err)
	}
	keyLine := "test-index=" + base64.StdEncoding.EncodeToString(indexPub) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "keys", "index.keys"), []byte(keyLine), 0o644); err != nil {
		t.Fatal(err)
	}
	return &testRegistry{
		dir: dir,
		options: options{
			indexPath: filepath.Join(dir, "index.json"), packagesDir: dir,
			keysFile: filepath.Join(dir, "keys", "index.keys"), offline: true, strict: true,
		},
		index:    index,
		indexKey: indexPriv,
	}
}

func signIndex(raw []byte, keyID string, priv ed25519.PrivateKey) ([]byte, error) {
	sum := sha256.Sum256(raw)
	obj := map[string]interface{}{
		"schema_version": 1, "key_id": keyID,
		"index_sha256": hex.EncodeToString(sum[:]),
		"signature":    base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw)),
	}
	return json.MarshalIndent(obj, "", "  ")
}

func TestRunValidRegistry(t *testing.T) {
	r := buildTestRegistry(t)
	if err := run(r.options); err != nil {
		t.Fatalf("run: %v", err)
	}
}

func rewriteIndex(t *testing.T, r *testRegistry, mutate func(map[string]interface{})) {
	t.Helper()
	raw, _ := json.Marshal(r.index)
	var doc map[string]interface{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	mutate(doc)
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.dir, "index.json"), out, 0o644); err != nil {
		t.Fatal(err)
	}
}

func firstVersion(doc map[string]interface{}) map[string]interface{} {
	plugins := doc["plugins"].([]interface{})
	p := plugins[0].(map[string]interface{})
	return p["versions"].([]interface{})[0].(map[string]interface{})
}

func TestRunBadPackageHash(t *testing.T) {
	r := buildTestRegistry(t)
	// 去掉索引签名，避免先被索引验签挡住；直接测包哈希失败。
	if err := os.Remove(filepath.Join(r.dir, "index.sig.json")); err != nil {
		t.Fatal(err)
	}
	rewriteIndex(t, r, func(doc map[string]interface{}) {
		firstVersion(doc)["sha256"] = strings.Repeat("0", 64)
	})
	r.options.allowUnsigned = true
	if err := run(r.options); err == nil || !strings.Contains(err.Error(), "SHA256 不匹配") {
		t.Fatalf("err=%v", err)
	}
}

func TestRunBadIndexSignature(t *testing.T) {
	r := buildTestRegistry(t)
	if err := os.WriteFile(filepath.Join(r.dir, "index.sig.json"), []byte(`{"schema_version":1,"key_id":"test-index","index_sha256":"`+strings.Repeat("0", 64)+`","signature":"`+base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(r.options); err == nil || !strings.Contains(err.Error(), "验签失败") {
		t.Fatalf("err=%v", err)
	}
}

func TestRunMissingPackageAndUnsignedIndex(t *testing.T) {
	r := buildTestRegistry(t)
	r.options.packagesDir = t.TempDir()
	if err := run(r.options); err == nil || !strings.Contains(err.Error(), "缺少本地包") {
		t.Fatalf("missing package err=%v", err)
	}

	r2 := buildTestRegistry(t)
	if err := os.Remove(filepath.Join(r2.dir, "index.sig.json")); err != nil {
		t.Fatal(err)
	}
	r2.options.allowUnsigned = false
	if err := run(r2.options); err == nil || !strings.Contains(err.Error(), "缺少签名") {
		t.Fatalf("unsigned err=%v", err)
	}
	r2.options.allowUnsigned = true
	if err := run(r2.options); err != nil {
		t.Fatalf("allow unsigned: %v", err)
	}
}

func TestRunStrictIndexWarnings(t *testing.T) {
	r := buildTestRegistry(t)
	// 去掉签名，改坏条目，避免重签。
	if err := os.Remove(filepath.Join(r.dir, "index.sig.json")); err != nil {
		t.Fatal(err)
	}
	rewriteIndex(t, r, func(doc map[string]interface{}) {
		firstVersion(doc)["permissions"] = []interface{}{"unknown.permission"}
	})
	r.options.allowUnsigned = true
	if err := run(r.options); err == nil || !strings.Contains(err.Error(), "问题") {
		t.Fatalf("strict err=%v", err)
	}
	r.options.strict = false
	if err := run(r.options); err != nil {
		t.Fatalf("non-strict: %v", err)
	}
}

// TestCommittedExampleInstallsAndResolves 校验仓库内示例包可安装、启用并解析为 MCP 启动规格。
// 官方插件仓库不包含主程序运行时（internal/mcp、internal/tools），因此这里只验证到
// pkg/plugin 的安装与规格解析边界；完整启动与工具调用由主程序 E2E 覆盖。
func TestCommittedExampleInstallsAndResolves(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("example package is amd64")
	}
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	root := filepath.Join("..", "..")
	zipPath := filepath.Join(root, "docs", "examples", "example-echo-1.0.0.zip")
	cfg := &core.Config{Version: core.Version, WorkDir: t.TempDir()}
	save := func(c *core.Config) error { return c.Save() }
	if _, err := plugin.InstallLocal(zipPath, cfg, save); err != nil {
		t.Fatalf("InstallLocal: %v", err)
	}
	if err := plugin.SetEnabled(cfg, "example-echo", true, save); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	specs, warnings := plugin.EnabledSpecs(cfg)
	if len(warnings) != 0 || len(specs) != 1 {
		t.Fatalf("specs=%+v warnings=%v", specs, warnings)
	}
	if specs[0].Command == "" || specs[0].Dir == "" || !specs[0].Enabled {
		t.Fatalf("MCP spec 解析不完整：%+v", specs[0])
	}
}

func TestCommittedExample(t *testing.T) {
	root := filepath.Join("..", "..")
	o := options{
		indexPath:   filepath.Join(root, "docs", "examples", "index.json"),
		packagesDir: filepath.Join(root, "docs", "examples"),
		keysFile:    filepath.Join(root, "docs", "examples", "keys", "index.keys"),
		offline:     true, strict: true,
	}
	if err := run(o); err != nil {
		t.Fatalf("example registry: %v", err)
	}
}
