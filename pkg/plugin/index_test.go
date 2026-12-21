package plugin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"win7harness/internal/core"
)

func makeTestIndex(t *testing.T) (raw []byte, sigRaw []byte, keys map[string]string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	raw = buildTestIndex(t, pubB64)
	sum := sha256.Sum256(raw)
	sig := ed25519.Sign(priv, raw)
	sigObj := IndexSignature{
		SchemaVersion: IndexSignatureSchemaVersion,
		KeyID:         "test",
		IndexSHA256:   hex.EncodeToString(sum[:]),
		Signature:     base64.StdEncoding.EncodeToString(sig),
	}
	sigRaw, err = json.MarshalIndent(sigObj, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return raw, sigRaw, map[string]string{"test": pubB64}
}

func buildTestIndex(t *testing.T, pubB64 string) []byte {
	t.Helper()
	version := func(ver string, yanked bool) map[string]interface{} {
		return map[string]interface{}{
			"version":         ver,
			"min_app_version": "1.0.0",
			"download":        "https://example.com/weather-" + ver + ".zip",
			"sha256":          strings.Repeat("a", 64),
			"size":            1234,
			"permissions":     []string{"process.exec"},
			"author_pubkey":   pubB64,
			"published_at":    "2026-12-10T00:00:00Z",
			"yanked":          yanked,
		}
	}
	doc := map[string]interface{}{
		"schema_version": 1,
		"generated_at":   "2026-12-10T00:00:00Z",
		"plugins": []map[string]interface{}{
			{
				"id": "example-weather", "name": "Weather", "summary": "Weather tools",
				"author": "example", "homepage": "https://example.com",
				"tags":     []string{"weather", "api"},
				"versions": []map[string]interface{}{version("1.0.0", false), version("1.2.0", false), version("1.1.0", true)},
			},
			{
				"id": "example-hello", "name": "Hello", "summary": "Hello tools",
				"versions": []map[string]interface{}{version("0.9.0", false)},
			},
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func newTestIndexServer(t *testing.T, raw, sig []byte, etag string) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	mux := http.NewServeMux()
	mux.HandleFunc("/index.json", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if etag != "" && r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	})
	mux.HandleFunc("/index.sig.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(sig)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestParseIndexAndSelectVersion(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw, _, _ := makeTestIndex(t)
	idx, warnings, err := ParseIndex(raw)
	if err != nil {
		t.Fatalf("ParseIndex: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if len(idx.Plugins) != 2 {
		t.Fatalf("plugins=%d", len(idx.Plugins))
	}
	if idx.Plugins[0].ID != "example-hello" || idx.Plugins[1].ID != "example-weather" {
		t.Fatalf("plugins not sorted: %+v", idx.Plugins)
	}
	v, ok := SelectVersion(idx, "example-weather", "^1.0")
	if !ok || v.Version != "1.2.0" {
		t.Fatalf("version=%+v ok=%v", v, ok)
	}
	if _, ok := SelectVersion(idx, "example-weather", "~1.1"); ok {
		t.Fatal("1.1.0 已撤回，不应选中")
	}
	if v, ok := SelectVersion(idx, "example-hello", ""); !ok || v.Version != "0.9.0" {
		t.Fatalf("latest=%+v ok=%v", v, ok)
	}
	if _, ok := FindIndexPlugin(idx, "example-weather"); !ok {
		t.Fatal("FindIndexPlugin failed")
	}
	if !v.Compatible() {
		t.Fatal("min_app_version=1.0.0 应与当前版本兼容")
	}
}

func TestParseIndexSkipsInvalidEntries(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw, _, _ := makeTestIndex(t)
	var doc map[string]interface{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["unknown_top"] = true
	plugins := doc["plugins"].([]interface{})
	valid := plugins[0].(map[string]interface{})
	badSHA := map[string]interface{}{}
	for k, v := range valid {
		badSHA[k] = v
	}
	badSHA["id"] = "example-badsha"
	badSHA["versions"] = []map[string]interface{}{{
		"version": "1.0.0", "min_app_version": "1.0.0",
		"download": "https://example.com/x.zip", "sha256": "too-short",
		"author_pubkey": valid["versions"].([]interface{})[0].(map[string]interface{})["author_pubkey"],
	}}
	dup := map[string]interface{}{}
	for k, v := range valid {
		dup[k] = v
	}
	dup["id"] = "example-weather"
	plugins = append(plugins, badSHA, dup)
	doc["plugins"] = plugins
	raw2, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	idx, warnings, err := ParseIndex(raw2)
	if err != nil {
		t.Fatalf("ParseIndex: %v", err)
	}
	if len(idx.Plugins) != 2 {
		t.Fatalf("valid plugins=%d, want 2", len(idx.Plugins))
	}
	if len(warnings) < 3 {
		t.Fatalf("warnings too few: %v", warnings)
	}
}

func TestParseIndexRejectsSchemaAndBadJSON(t *testing.T) {
	if _, _, err := ParseIndex([]byte(`{"schema_version":2,"plugins":[]}`)); err == nil {
		t.Fatal("schema_version=2 应拒绝")
	}
	if _, _, err := ParseIndex([]byte(`{bad json`)); err == nil {
		t.Fatal("坏 JSON 应拒绝")
	}
	if _, _, err := ParseIndex(nil); err == nil {
		t.Fatal("空索引应拒绝")
	}
}

func TestVerifyIndexSignature(t *testing.T) {
	raw, sigRaw, keys := makeTestIndex(t)
	sig, err := ParseIndexSignature(sigRaw)
	if err != nil {
		t.Fatalf("ParseIndexSignature: %v", err)
	}
	keyID, err := VerifyIndexSignature(raw, sig, keys)
	if err != nil || keyID != "test" {
		t.Fatalf("verify: keyID=%q err=%v", keyID, err)
	}
	if _, err := VerifyIndexSignature([]byte(`{"changed":true}`), sig, keys); err == nil {
		t.Fatal("篡改索引应验签失败")
	}
	if _, err := VerifyIndexSignature(raw, sig, map[string]string{"test": base64.StdEncoding.EncodeToString(make([]byte, 32))}); err == nil {
		t.Fatal("错误公钥应验签失败")
	}
	if _, err := VerifyIndexSignature(raw, sig, nil); err == nil {
		t.Fatal("缺少公钥应失败")
	}
	if _, err := ParseIndexSignature([]byte(`{"schema_version":1,"key_id":"test","index_sha256":"x","signature":"y","extra":1}`)); err == nil {
		t.Fatal("未知字段应拒绝")
	}
}

func TestIndexSignatureURL(t *testing.T) {
	cases := map[string]string{
		"https://example.com/index.json":             "https://example.com/index.sig.json",
		"https://example.com/plugins/index.json":     "https://example.com/plugins/index.sig.json",
		"https://example.com/plugins/index.json?v=1": "https://example.com/plugins/index.sig.json?v=1",
		"https://example.com/plugins":                "https://example.com/plugins.sig.json",
	}
	for in, want := range cases {
		if got := IndexSignatureURL(in); got != want {
			t.Errorf("IndexSignatureURL(%q)=%q want %q", in, got, want)
		}
	}
}

func TestFetchIndexAndCache(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw, sigRaw, keys := makeTestIndex(t)
	srv, hits := newTestIndexServer(t, raw, sigRaw, `"v1"`)
	cfg := &core.Config{
		PluginIndexURL: srv.URL + "/index.json",
		PluginIndexKeys: []core.PluginIndexKey{
			{KeyID: "test", Pubkey: keys["test"]},
		},
	}
	opts := DefaultIndexOptions()
	opts.HTTPClient = srv.Client()

	idx, st, err := FetchIndex(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("FetchIndex: %v", err)
	}
	if !st.Verified || st.KeyID != "test" || st.Count != 2 || st.FromCache {
		t.Fatalf("status=%+v", st)
	}
	if idx == nil || len(idx.Plugins) != 2 {
		t.Fatalf("index=%+v", idx)
	}
	if _, err := os.Stat(IndexDir() + string(os.PathSeparator) + IndexFile); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	if _, err := os.Stat(IndexDir() + string(os.PathSeparator) + IndexSignatureFile); err != nil {
		t.Fatalf("signature cache not written: %v", err)
	}
	cached, err := LoadCachedIndex()
	if err != nil || cached == nil {
		t.Fatalf("LoadCachedIndex: %v", err)
	}
	if cached.Meta.ETag != `"v1"` {
		t.Fatalf("etag=%q", cached.Meta.ETag)
	}
	st2, err := IndexStatusFromCache()
	if err != nil || !st2.FromCache || st2.Count != 2 {
		t.Fatalf("status from cache=%+v err=%v", st2, err)
	}

	_, st3, err := FetchIndex(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("second FetchIndex: %v", err)
	}
	if !st3.FromCache || st3.Stale || st3.Count != 2 || !strings.Contains(st3.Warning, "304") {
		t.Fatalf("second status=%+v", st3)
	}
	if atomic.LoadInt32(hits) != 2 {
		t.Fatalf("hits=%d", atomic.LoadInt32(hits))
	}
}

func TestFetchIndexFallsBackToCache(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw, sigRaw, keys := makeTestIndex(t)
	srv, _ := newTestIndexServer(t, raw, sigRaw, `"v1"`)
	cfg := &core.Config{
		PluginIndexURL: srv.URL + "/index.json",
		PluginIndexKeys: []core.PluginIndexKey{
			{KeyID: "test", Pubkey: keys["test"]},
		},
	}
	opts := DefaultIndexOptions()
	opts.HTTPClient = srv.Client()
	if _, _, err := FetchIndex(context.Background(), cfg, opts); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	cfg.PluginIndexURL = bad.URL + "/index.json"
	idx, st, err := FetchIndex(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("fallback should not fail: %v", err)
	}
	if idx == nil || len(idx.Plugins) != 2 || !st.Stale || !strings.Contains(st.Warning, "上次缓存") {
		t.Fatalf("fallback idx=%+v status=%+v", idx, st)
	}
}

func TestFetchIndexTimeoutFallsBackToCache(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw, sigRaw, keys := makeTestIndex(t)
	srv, _ := newTestIndexServer(t, raw, sigRaw, "")
	cfg := &core.Config{
		PluginIndexURL: srv.URL + "/index.json",
		PluginIndexKeys: []core.PluginIndexKey{
			{KeyID: "test", Pubkey: keys["test"]},
		},
	}
	opts := DefaultIndexOptions()
	opts.HTTPClient = srv.Client()
	if _, _, err := FetchIndex(context.Background(), cfg, opts); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	defer slow.Close()
	cfg.PluginIndexURL = slow.URL + "/index.json"
	opts.Timeout = 50 * time.Millisecond
	idx, st, err := FetchIndex(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("timeout fallback should not fail: %v", err)
	}
	if idx == nil || len(idx.Plugins) != 2 || !st.Stale || !st.Offline {
		t.Fatalf("timeout fallback idx=%+v status=%+v", idx, st)
	}
}

func TestFetchIndexOfflineModeUsesCache(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw, sigRaw, keys := makeTestIndex(t)
	srv, hits := newTestIndexServer(t, raw, sigRaw, "")
	cfg := &core.Config{
		PluginIndexURL: srv.URL + "/index.json",
		PluginIndexKeys: []core.PluginIndexKey{
			{KeyID: "test", Pubkey: keys["test"]},
		},
	}
	opts := DefaultIndexOptions()
	opts.HTTPClient = srv.Client()
	if _, _, err := FetchIndex(context.Background(), cfg, opts); err != nil {
		t.Fatalf("seed cache: %v", err)
	}
	cfg.OfflineMode = true
	idx, st, err := FetchIndex(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("offline cache: %v", err)
	}
	if idx == nil || len(idx.Plugins) != 2 || !st.Offline || !st.Stale {
		t.Fatalf("offline idx=%+v status=%+v", idx, st)
	}
	if atomic.LoadInt32(hits) != 1 {
		t.Fatalf("offline mode should not hit network, hits=%d", atomic.LoadInt32(hits))
	}
}

func TestFetchIndexNoCacheFailure(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	cfg := &core.Config{PluginIndexURL: bad.URL + "/index.json"}
	opts := DefaultIndexOptions()
	opts.HTTPClient = bad.Client()
	if _, _, err := FetchIndex(context.Background(), cfg, opts); err == nil {
		t.Fatal("无缓存且服务端失败应返回错误")
	}
	if _, err := IndexStatusFromCache(); err == nil {
		t.Fatal("无缓存时 IndexStatusFromCache 应返回错误")
	}
}

func TestFetchIndexSignatureRules(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw, sigRaw, keys := makeTestIndex(t)
	_ = sigRaw

	// 无签名：默认拒绝，AllowUnsigned 放行。
	noSig := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.json" {
			_, _ = w.Write(raw)
			return
		}
		http.NotFound(w, r)
	}))
	defer noSig.Close()
	cfg := &core.Config{PluginIndexURL: noSig.URL + "/index.json"}
	opts := DefaultIndexOptions()
	opts.HTTPClient = noSig.Client()
	if _, _, err := FetchIndex(context.Background(), cfg, opts); err == nil {
		t.Fatal("默认应要求签名")
	}
	opts.AllowUnsigned = true
	_, st, err := FetchIndex(context.Background(), cfg, opts)
	if err != nil {
		t.Fatalf("AllowUnsigned: %v", err)
	}
	if st.Verified || !strings.Contains(st.Warning, "未签名") {
		t.Fatalf("unsigned status=%+v", st)
	}

	// 错误签名：即使 AllowUnsigned 也拒绝。
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	badSig := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.sig.json" {
			_, _ = w.Write([]byte(`{"schema_version":1,"key_id":"test","index_sha256":"` + strings.Repeat("0", 64) + `","signature":"` + base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)) + `"}`))
			return
		}
		_, _ = w.Write(raw)
	}))
	defer badSig.Close()
	cfg.PluginIndexURL = badSig.URL + "/index.json"
	opts.HTTPClient = badSig.Client()
	if _, _, err := FetchIndex(context.Background(), cfg, opts); err == nil {
		t.Fatal("坏签名应拒绝")
	}
	_ = keys
}

func TestMirrorDownloadURL(t *testing.T) {
	// 国内镜像暂缓：新官方仓库地址与任何其他地址都返回空（不回退到镜像）。
	for _, in := range []string{
		"https://raw.githubusercontent.com/zarakane1337-arch/WIN7Harness-Official-Plugins/main/registry/plugins/pdf-tools-0.2.0.zip",
		"",
		"https://example.com/x.zip",
		"https://raw.githubusercontent.com/other/repo/main/x.zip",
	} {
		if got := MirrorDownloadURL(in); got != "" {
			t.Errorf("MirrorDownloadURL(%q)=%q，应返回空", in, got)
		}
	}
}
