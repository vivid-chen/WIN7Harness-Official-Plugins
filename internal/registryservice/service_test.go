package registryservice

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"win7harness/pkg/plugin"
)

func uploadRequest(t *testing.T, url, token, zipPath string) *http.Request {
	return uploadRequestFields(t, url, token, zipPath, nil)
}

func uploadRequestFields(t *testing.T, url, token, zipPath string, extra map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("zip", filepath.Base(zipPath))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := io.Copy(fw, f); err != nil {
		t.Fatal(err)
	}
	_ = mw.WriteField("notes", "test submission")
	for k, v := range extra {
		_ = mw.WriteField(k, v)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, url, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func TestUploadReviewAudit(t *testing.T) {
	publicDir := t.TempDir()
	svc, err := New(Options{
		DataDir: t.TempDir(), PublicDir: publicDir, PublicURL: "https://registry.example",
		AdminToken: "secret", Maintainers: []string{"maint"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()
	zipPath := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")

	// 未授权。
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "", zipPath))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status=%d body=%s", rr.Code, rr.Body.String())
	}

	// 上传。
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "secret", zipPath))
	if rr.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rr.Code, rr.Body.String())
	}
	var sub Submission
	if err := json.Unmarshal(rr.Body.Bytes(), &sub); err != nil {
		t.Fatal(err)
	}
	if sub.ID == "" || sub.PluginID != "example-echo" || sub.Status != "pending" || !sub.Verified {
		t.Fatalf("submission=%+v", sub)
	}

	// 列表（维护者可见全部）。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/submissions", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), sub.ID) {
		t.Fatalf("list status=%d body=%s", rr.Code, rr.Body.String())
	}

	// 审核通过。
	body := strings.NewReader(`{"decision":"approve","reason":"ok"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/submissions/"+sub.ID+"/review", body)
	req.Header.Set("Authorization", "Bearer secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("review status=%d body=%s", rr.Code, rr.Body.String())
	}
	var reviewed Submission
	if err := json.Unmarshal(rr.Body.Bytes(), &reviewed); err != nil {
		t.Fatal(err)
	}
	if reviewed.Status != "approved" || reviewed.PublicPath == "" {
		t.Fatalf("reviewed=%+v", reviewed)
	}
	if _, err := os.Stat(reviewed.PublicPath); err != nil {
		t.Fatalf("public package missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(publicDir, "pending.json")); err != nil {
		t.Fatalf("pending.json missing: %v", err)
	}

	// 审计。
	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	var audit []AuditEntry
	if err := json.Unmarshal(rr.Body.Bytes(), &audit); err != nil {
		t.Fatal(err)
	}
	if len(audit) < 2 {
		t.Fatalf("audit=%+v", audit)
	}
}

func TestRateLimit(t *testing.T) {
	svc, err := New(Options{DataDir: t.TempDir(), PublicDir: t.TempDir(), RateLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("first status=%d", rr.Code)
	}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusTooManyRequests || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("second status=%d retry=%q", rr.Code, rr.Header().Get("Retry-After"))
	}
}

func TestRootPage(t *testing.T) {
	svc, err := New(Options{DataDir: t.TempDir(), PublicDir: t.TempDir(), Maintainers: []string{"alice"}})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "WIN7 Harness Registry") ||
		!strings.Contains(rr.Body.String(), "未配置 GitHub OAuth") {
		t.Fatalf("anonymous root=%d %s", rr.Code, rr.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(sessionFor(t, svc, "alice"))
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	body := rr.Body.String()
	if rr.Code != http.StatusOK || !strings.Contains(body, "alice") || !strings.Contains(body, "上传插件") ||
		!strings.Contains(body, "维护者") {
		t.Fatalf("logged-in root=%d %s", rr.Code, body)
	}
}

func TestScannerRejectsUpload(t *testing.T) {
	svc, err := New(Options{
		DataDir: t.TempDir(), PublicDir: t.TempDir(), AdminToken: "secret",
		Scan: func(path string) error { return errors.New("eicar test signature") },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	rr := httptest.NewRecorder()
	zipPath := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")
	svc.Handler().ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "secret", zipPath))
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	list, err := svc.listSubmissions("admin", true)
	if err != nil || len(list) != 0 {
		t.Fatalf("scanner-rejected upload stored: %d %v", len(list), err)
	}
}

func TestBackupRestore(t *testing.T) {
	dataDir, publicDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(publicDir, "index.json"), []byte(`{"schema_version":1,"plugins":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	svc, err := New(Options{DataDir: dataDir, PublicDir: publicDir, AdminToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")
	rr := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "secret", zipPath))
	if rr.Code != http.StatusCreated {
		t.Fatalf("upload=%d %s", rr.Code, rr.Body.String())
	}
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}

	backupPath := filepath.Join(t.TempDir(), "backup.zip")
	if err := Backup(dataDir, publicDir, backupPath); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	newData := filepath.Join(t.TempDir(), "data")
	newPublic := filepath.Join(t.TempDir(), "public")
	if err := Restore(backupPath, newData, newPublic); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(newPublic, "index.json")); err != nil {
		t.Fatalf("public index not restored: %v", err)
	}
	svc2, err := New(Options{DataDir: newData, PublicDir: newPublic, AdminToken: "secret"})
	if err != nil {
		t.Fatalf("open restored: %v", err)
	}
	defer svc2.Close()
	list, err := svc2.listSubmissions("admin", true)
	if err != nil || len(list) != 1 {
		t.Fatalf("restored submissions=%d err=%v", len(list), err)
	}
	if !pathWithin(filepath.Join(newData, "quarantine"), list[0].ID) {
		t.Fatalf("quarantine file restored? %+v", list[0])
	}
}

func pathWithin(dir, id string) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), id) {
			return true
		}
	}
	return false
}

func sessionFor(t *testing.T, svc *Service, login string) *http.Cookie {
	t.Helper()
	rr := httptest.NewRecorder()
	svc.setSession(rr, login)
	for _, c := range rr.Result().Cookies() {
		if c.Name == "w7h_session" {
			return c
		}
	}
	t.Fatalf("no session cookie for %s", login)
	return nil
}

func TestMultiReviewerApproval(t *testing.T) {
	svc, err := New(Options{
		DataDir: t.TempDir(), PublicDir: t.TempDir(), AdminToken: "secret",
		Maintainers: []string{"alice", "bob"}, RequiredApprovals: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()
	zipPath := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "secret", zipPath))
	if rr.Code != http.StatusCreated {
		t.Fatalf("upload=%d %s", rr.Code, rr.Body.String())
	}
	var sub Submission
	if err := json.Unmarshal(rr.Body.Bytes(), &sub); err != nil {
		t.Fatal(err)
	}
	review := func(login string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/submissions/"+sub.ID+"/review", strings.NewReader(`{"decision":"approve","reason":"ok"}`))
		req.AddCookie(sessionFor(t, svc, login))
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}
	rr = review("alice")
	if rr.Code != http.StatusOK {
		t.Fatalf("alice review=%d %s", rr.Code, rr.Body.String())
	}
	var first Submission
	_ = json.Unmarshal(rr.Body.Bytes(), &first)
	if first.Status != "pending" || len(first.Reviews) != 1 {
		t.Fatalf("after one approval=%+v", first)
	}
	rr = review("bob")
	if rr.Code != http.StatusOK {
		t.Fatalf("bob review=%d %s", rr.Code, rr.Body.String())
	}
	var second Submission
	_ = json.Unmarshal(rr.Body.Bytes(), &second)
	if second.Status != "approved" || second.PublicPath == "" || len(second.Reviews) != 2 {
		t.Fatalf("after two approvals=%+v", second)
	}
	if rr = review("alice"); rr.Code != http.StatusConflict {
		t.Fatalf("duplicate approval=%d", rr.Code)
	}
}

func TestGitHubOAuthSession(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_, _ = w.Write([]byte(`{"access_token":"tok"}`))
		case "/user":
			_, _ = w.Write([]byte(`{"login":"alice"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldAuth, oldToken, oldUser := githubOAuthAuthorizeURL, githubOAuthTokenURL, githubAPIUserURL
	githubOAuthAuthorizeURL = srv.URL + "/authorize"
	githubOAuthTokenURL = srv.URL + "/token"
	githubAPIUserURL = srv.URL + "/user"
	defer func() {
		githubOAuthAuthorizeURL, githubOAuthTokenURL, githubAPIUserURL = oldAuth, oldToken, oldUser
	}()

	svc, err := New(Options{
		DataDir: t.TempDir(), PublicDir: t.TempDir(),
		GitHubID: "cid", GitHubSecret: "sec", BaseURL: "http://127.0.0.1:8092",
		Maintainers: []string{"alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/auth/github", nil))
	if rr.Code != http.StatusFound || !strings.Contains(rr.Header().Get("Location"), "client_id=cid") {
		t.Fatalf("start status=%d loc=%q", rr.Code, rr.Header().Get("Location"))
	}
	var state string
	for _, c := range rr.Result().Cookies() {
		if c.Name == "w7h_oauth_state" {
			state = c.Value
		}
	}
	if state == "" {
		t.Fatal("missing oauth state cookie")
	}

	req := httptest.NewRequest(http.MethodGet, "/auth/github/callback?code=abc&state="+state, nil)
	req.AddCookie(&http.Cookie{Name: "w7h_oauth_state", Value: state})
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("callback status=%d body=%s", rr.Code, rr.Body.String())
	}
	var session string
	for _, c := range rr.Result().Cookies() {
		if c.Name == "w7h_session" {
			session = c.Value
		}
	}
	if session == "" {
		t.Fatal("missing session cookie")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.AddCookie(&http.Cookie{Name: "w7h_session", Value: session})
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"login":"alice"`) || !strings.Contains(rr.Body.String(), `"reviewer":true`) {
		t.Fatalf("me status=%d body=%s", rr.Code, rr.Body.String())
	}
}

func fileSHA(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// rezip 保留文件内容但重写 ZIP 元数据，用于构造“同版本、不同整包哈希”的替换包。
func rezip(t *testing.T, src, dst string) {
	t.Helper()
	zr, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		hdr := &zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: time.Now()}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(w, rc); err != nil {
			t.Fatal(err)
		}
		rc.Close()
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestReviewSLAQueueMetrics(t *testing.T) {
	svc, err := New(Options{
		DataDir: t.TempDir(), PublicDir: t.TempDir(), AdminToken: "secret",
		ReviewSLA: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()
	zipPath := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "secret", zipPath))
	if rr.Code != http.StatusCreated {
		t.Fatalf("upload=%d %s", rr.Code, rr.Body.String())
	}
	var sub Submission
	if err := json.Unmarshal(rr.Body.Bytes(), &sub); err != nil {
		t.Fatal(err)
	}
	if sub.DueAt == "" {
		t.Fatal("missing due_at")
	}
	if due, _ := time.Parse(time.RFC3339, sub.DueAt); due.Sub(mustTime(t, sub.CreatedAt)) != time.Hour {
		t.Fatalf("due=%s created=%s", sub.DueAt, sub.CreatedAt)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/queue", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), sub.ID) || !strings.Contains(rr.Body.String(), `"overdue":false`) {
		t.Fatalf("queue=%d %s", rr.Code, rr.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/submissions/"+sub.ID+"/review", strings.NewReader(`{"decision":"approve","reason":"ok"}`))
	req.Header.Set("Authorization", "Bearer secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("review=%d %s", rr.Code, rr.Body.String())
	}
	var reviewed Submission
	_ = json.Unmarshal(rr.Body.Bytes(), &reviewed)
	if reviewed.FirstReviewedAt == "" {
		t.Fatal("missing first_reviewed_at")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/metrics", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"pending":0`) ||
		!strings.Contains(rr.Body.String(), `"reviewed":1`) ||
		!strings.Contains(rr.Body.String(), `"sla_seconds":3600`) {
		t.Fatalf("metrics=%d %s", rr.Code, rr.Body.String())
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestExplicitVersionReplace(t *testing.T) {
	publicDir := t.TempDir()
	raw, err := os.ReadFile(filepath.Join("..", "..", "registry", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(publicDir, "index.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	idx, _, err := plugin.ParseIndex(raw)
	if err != nil {
		t.Fatal(err)
	}
	_, existing, ok := plugin.FindIndexVersion(idx, "example-echo", "1.0.0")
	if !ok {
		t.Fatal("official example missing")
	}
	if err := os.MkdirAll(filepath.Join(publicDir, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	official := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")
	publicZip := filepath.Join(publicDir, "plugins", "example-echo-1.0.0.zip")
	orig, err := os.ReadFile(official)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(publicZip, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(t.TempDir(), "replacement.zip")
	rezip(t, official, replacement)
	newSHA := fileSHA(t, replacement)
	if strings.EqualFold(newSHA, existing.SHA256) {
		t.Fatal("replacement hash should differ")
	}

	svc, err := New(Options{DataDir: t.TempDir(), PublicDir: publicDir, AdminToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()

	// 普通重复版本仍拒绝。
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "secret", replacement))
	if rr.Code != http.StatusConflict {
		t.Fatalf("plain duplicate=%d %s", rr.Code, rr.Body.String())
	}
	// 期望哈希不匹配拒绝。
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequestFields(t, "/api/v1/submissions", "secret", replacement, map[string]string{
		"replace": "1", "replace_reason": "security", "expected_sha256": strings.Repeat("a", 64),
	}))
	if rr.Code != http.StatusConflict {
		t.Fatalf("bad expected hash=%d %s", rr.Code, rr.Body.String())
	}
	// 维护者显式替换。
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequestFields(t, "/api/v1/submissions", "secret", replacement, map[string]string{
		"replace": "1", "replace_reason": "security", "expected_sha256": existing.SHA256,
	}))
	if rr.Code != http.StatusCreated {
		t.Fatalf("replace upload=%d %s", rr.Code, rr.Body.String())
	}
	var sub Submission
	if err := json.Unmarshal(rr.Body.Bytes(), &sub); err != nil {
		t.Fatal(err)
	}
	if !sub.Replace || sub.PreviousSHA256 != existing.SHA256 {
		t.Fatalf("submission=%+v", sub)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/submissions/"+sub.ID+"/review", strings.NewReader(`{"decision":"approve","reason":"ok"}`))
	req.Header.Set("Authorization", "Bearer secret")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("review=%d %s", rr.Code, rr.Body.String())
	}
	var reviewed Submission
	_ = json.Unmarshal(rr.Body.Bytes(), &reviewed)
	if reviewed.Status != "approved" || reviewed.ReplacedArchive == "" {
		t.Fatalf("reviewed=%+v", reviewed)
	}
	if got := fileSHA(t, reviewed.ReplacedArchive); got != existing.SHA256 {
		t.Fatalf("archive hash=%s want %s", got, existing.SHA256)
	}
	if got := fileSHA(t, publicZip); got != newSHA {
		t.Fatalf("public hash=%s want %s", got, newSHA)
	}
	pending, _ := os.ReadFile(filepath.Join(publicDir, "pending.json"))
	if !strings.Contains(string(pending), `"replace"`) || !strings.Contains(string(pending), existing.SHA256) {
		t.Fatalf("pending=%s", pending)
	}
}

func TestDuplicateAndPublicIndex(t *testing.T) {
	publicDir := t.TempDir()
	raw, err := os.ReadFile(filepath.Join("..", "..", "registry", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(publicDir, "index.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	svc, err := New(Options{DataDir: t.TempDir(), PublicDir: publicDir, AdminToken: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := svc.Handler()

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/index.json", nil))
	if rr.Code != http.StatusOK || !bytes.Equal(rr.Body.Bytes(), raw) {
		t.Fatalf("public index status=%d len=%d", rr.Code, rr.Body.Len())
	}

	zipPath := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, uploadRequest(t, "/api/v1/submissions", "secret", zipPath))
	if rr.Code != http.StatusConflict {
		t.Fatalf("duplicate status=%d body=%s", rr.Code, rr.Body.String())
	}
}
