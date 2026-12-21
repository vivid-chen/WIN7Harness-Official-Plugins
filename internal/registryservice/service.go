// Package registryservice is the minimal official plugin registry backend:
// submission upload, maintainer review and an audit trail.
//
// It deliberately does not hold the index signing key. Approval copies the
// package into the public download directory and records a publish handoff;
// the signed index is produced separately by cmd/registryadmin.
package registryservice

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"win7harness/pkg/plugin"
)

const (
	bucketSubmissions = "submissions"
	bucketAudit       = "audit"
	bucketUsers       = "users"

	maxUploadBytes = plugin.MaxZipTotalBytes + 8<<20
	sessionTTL     = 24 * time.Hour
)

// registryHTTPClient 给 GitHub OAuth/API 调用设置总超时。
var registryHTTPClient = &http.Client{Timeout: 20 * time.Second}

// 这些地址在测试里可替换；生产固定为 GitHub。
var (
	githubOAuthAuthorizeURL = "https://github.com/login/oauth/authorize"
	githubOAuthTokenURL     = "https://github.com/login/oauth/access_token"
	githubAPIUserURL        = "https://api.github.com/user"
)

// Options configures the service.
type Options struct {
	DataDir      string
	PublicDir    string
	PublicURL    string
	AdminToken   string
	Maintainers  []string
	GitHubID     string
	GitHubSecret string
	BaseURL      string
	// RateLimit 是每个来源 IP 每分钟的请求上限；0 表示不限制（测试用）。
	RateLimit int
	// Scan 是可选的病毒/内容扫描钩子；返回非 nil 时拒绝该上传。
	Scan func(path string) error
	// RequiredApprovals 是发布前需要的不同维护者批准数；0 按 1 处理。
	RequiredApprovals int
	// ReviewSLA 是首次审核的目标时长；0 表示不计算到期时间。
	ReviewSLA time.Duration
}

// Review 是一条审核记录。
type Review struct {
	Reviewer string `json:"reviewer"`
	Decision string `json:"decision"` // approve | reject
	Reason   string `json:"reason,omitempty"`
	At       string `json:"at"`
}

// Submission is one uploaded plugin version awaiting review.
type Submission struct {
	ID              string   `json:"id"`
	PluginID        string   `json:"plugin_id"`
	Version         string   `json:"version"`
	Name            string   `json:"name"`
	Author          string   `json:"author"`
	SHA256          string   `json:"sha256"`
	Size            int64    `json:"size"`
	Verified        bool     `json:"verified"`
	Permissions     []string `json:"permissions,omitempty"`
	Dependencies    []string `json:"dependencies,omitempty"`
	Notes           string   `json:"notes,omitempty"`
	Status          string   `json:"status"` // pending | approved | rejected
	AuthorLogin     string   `json:"author_login"`
	CreatedAt       string   `json:"created_at"`
	DueAt           string   `json:"due_at,omitempty"`
	FirstReviewedAt string   `json:"first_reviewed_at,omitempty"`
	Reviews         []Review `json:"reviews,omitempty"`
	ZipPath         string   `json:"-"`
	PublicPath      string   `json:"public_path,omitempty"`
	// Replace 表示这是维护者对已发布版本的显式替换。
	Replace         bool   `json:"replace,omitempty"`
	ReplaceReason   string `json:"replace_reason,omitempty"`
	PreviousSHA256  string `json:"previous_sha256,omitempty"`
	ReplacedArchive string `json:"replaced_archive,omitempty"`
}

// AuditEntry is an append-only record of a privileged action.
type AuditEntry struct {
	At     string `json:"at"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target"`
	Detail string `json:"detail,omitempty"`
}

// Service is the registry HTTP backend.
type Service struct {
	opts    Options
	db      *bolt.DB
	secret  []byte
	limiter *rateLimiter
	handler http.Handler
}

// New opens the database and prepares the HTTP handler.
func New(opts Options) (*Service, error) {
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, errors.New("DataDir 不能为空")
	}
	if strings.TrimSpace(opts.PublicDir) == "" {
		return nil, errors.New("PublicDir 不能为空")
	}
	if err := os.MkdirAll(opts.DataDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(opts.PublicDir, "plugins"), 0o755); err != nil {
		return nil, err
	}
	db, err := bolt.Open(filepath.Join(opts.DataDir, "registry.db"), 0o600, &bolt.Options{Timeout: 3 * time.Second})
	if err != nil {
		return nil, err
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		for _, name := range []string{bucketSubmissions, bucketAudit, bucketUsers} {
			if _, err := tx.CreateBucketIfNotExists([]byte(name)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		db.Close()
		return nil, err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		db.Close()
		return nil, err
	}
	s := &Service{opts: opts, db: db, secret: secret}
	if opts.RateLimit > 0 {
		s.limiter = newRateLimiter(opts.RateLimit, time.Minute)
	}
	var h http.Handler = s.routes()
	if s.limiter != nil {
		h = s.limiter.middleware(h)
	}
	s.handler = h
	return s, nil
}

// rateLimiter 是固定窗口的每 IP 限流，足够挡住误刷与最简单的暴力请求。
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	seen   map[string]*rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, seen: map[string]*rateWindow{}}
}

func (l *rateLimiter) allow(ip string) (bool, time.Duration) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.seen[ip]
	if b == nil || now.Sub(b.start) >= l.window {
		l.seen[ip] = &rateWindow{start: now, count: 1}
		return true, 0
	}
	if b.count >= l.limit {
		return false, l.window - now.Sub(b.start)
	}
	b.count++
	return true, 0
}

func (l *rateLimiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || ip == "" {
			ip = r.RemoteAddr
		}
		if ok, retry := l.allow(ip); !ok {
			secs := int(retry.Seconds() + 0.5)
			if secs < 1 {
				secs = 1
			}
			w.Header().Set("Retry-After", fmt.Sprint(secs))
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Close releases the database.
func (s *Service) Close() error { return s.db.Close() }

// Handler returns the HTTP handler.
func (s *Service) Handler() http.Handler { return s.handler }

func (s *Service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleRoot)
	mux.HandleFunc("/index.json", s.handlePublicFile("index.json"))
	mux.HandleFunc("/index.sig.json", s.handlePublicFile("index.sig.json"))
	mux.Handle("/plugins/", http.StripPrefix("/plugins/", http.FileServer(http.Dir(filepath.Join(s.opts.PublicDir, "plugins")))))
	mux.HandleFunc("/auth/github", s.handleGitHubStart)
	mux.HandleFunc("/auth/github/callback", s.handleGitHubCallback)
	mux.HandleFunc("/api/v1/me", s.handleMe)
	mux.HandleFunc("/api/v1/submissions", s.handleSubmissions)
	mux.HandleFunc("/api/v1/submissions/", s.handleSubmission)
	mux.HandleFunc("/api/v1/audit", s.handleAudit)
	mux.HandleFunc("/api/v1/queue", s.handleQueue)
	mux.HandleFunc("/api/v1/metrics", s.handleMetrics)
	return mux
}

func (s *Service) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.renderRoot(w, r)
}

func (s *Service) handlePublicFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		http.ServeFile(w, r, filepath.Join(s.opts.PublicDir, name))
	}
}

func (s *Service) handleMe(w http.ResponseWriter, r *http.Request) {
	login, reviewer, ok := s.currentUser(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"login": login, "reviewer": reviewer})
}

func (s *Service) handleSubmissions(w http.ResponseWriter, r *http.Request) {
	login, reviewer, ok := s.currentUser(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.Method {
	case http.MethodGet:
		list, err := s.listSubmissions(login, reviewer)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		s.handleUpload(w, r, login, reviewer)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Service) handleUpload(w http.ResponseWriter, r *http.Request, login string, reviewer bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+1<<20)
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		http.Error(w, "上传格式错误或超过大小限制："+err.Error(), http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("zip")
	if err != nil {
		http.Error(w, "缺少 zip 文件字段", http.StatusBadRequest)
		return
	}
	defer file.Close()
	notes := strings.TrimSpace(r.FormValue("notes"))

	id := newID()
	qdir := filepath.Join(s.opts.DataDir, "quarantine")
	if err := os.MkdirAll(qdir, 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	zipPath := filepath.Join(qdir, id+".zip")
	if err := saveUpload(file, zipPath, maxUploadBytes); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(zipPath)
		}
	}()

	if s.opts.Scan != nil {
		if err := s.opts.Scan(zipPath); err != nil {
			http.Error(w, "扫描未通过："+err.Error(), http.StatusUnprocessableEntity)
			return
		}
	}
	sum, size, err := hashFile(zipPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	pv, err := plugin.PreviewArchive(zipPath)
	if err != nil {
		http.Error(w, "插件包校验失败："+err.Error(), http.StatusBadRequest)
		return
	}
	if !pv.Verified {
		http.Error(w, "官方 registry 要求作者签名", http.StatusBadRequest)
		return
	}
	idx, err := s.loadPublicIndex()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	replace, replaceReason, previousSHA := false, "", ""
	if idx != nil {
		if _, existing, exists := plugin.FindIndexVersion(idx, pv.ID, pv.Version); exists {
			if !reviewer || r.FormValue("replace") != "1" {
				http.Error(w, fmt.Sprintf("%s %s 已在官方索引中（替换需维护者）", pv.ID, pv.Version), http.StatusConflict)
				return
			}
			replaceReason = strings.TrimSpace(r.FormValue("replace_reason"))
			expected := strings.TrimSpace(r.FormValue("expected_sha256"))
			switch {
			case replaceReason == "":
				http.Error(w, "替换必须填写 replace_reason", http.StatusBadRequest)
				return
			case expected == "":
				http.Error(w, "替换必须提供 expected_sha256", http.StatusBadRequest)
				return
			case !strings.EqualFold(expected, existing.SHA256):
				http.Error(w, "expected_sha256 与当前索引版本不一致", http.StatusConflict)
				return
			case strings.EqualFold(sum, existing.SHA256):
				http.Error(w, "替换包与当前版本相同", http.StatusBadRequest)
				return
			}
			replace, previousSHA = true, existing.SHA256
		}
		for _, dep := range pv.Dependencies {
			depID, constraint, _ := strings.Cut(dep, " ")
			if _, ok := plugin.SelectVersion(idx, depID, constraint); !ok {
				http.Error(w, fmt.Sprintf("依赖不可解：%s", dep), http.StatusBadRequest)
				return
			}
		}
	}
	permCodes := make([]string, 0, len(pv.Permissions))
	for _, p := range pv.Permissions {
		permCodes = append(permCodes, p.Code)
	}
	created := time.Now().UTC()
	sub := Submission{
		ID: id, PluginID: pv.ID, Version: pv.Version, Name: pv.Name, Author: pv.Author,
		SHA256: sum, Size: size, Verified: pv.Verified,
		Permissions: permCodes, Dependencies: append([]string(nil), pv.Dependencies...),
		Notes: notes, Status: "pending", AuthorLogin: login,
		CreatedAt: created.Format(time.RFC3339), ZipPath: zipPath,
	}
	if s.opts.ReviewSLA > 0 {
		sub.DueAt = created.Add(s.opts.ReviewSLA).Format(time.RFC3339)
	}
	if replace {
		sub.Replace = true
		sub.ReplaceReason = replaceReason
		sub.PreviousSHA256 = previousSHA
	}
	if header != nil && header.Filename != "" {
		sub.Notes = strings.TrimSpace(sub.Notes + " [" + filepath.Base(header.Filename) + "]")
	}
	if err := s.putJSON(bucketSubmissions, id, sub); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	cleanup = false
	_ = s.audit(login, "submit", id, pv.ID+" "+pv.Version)
	writeJSON(w, http.StatusCreated, sub)
}

func (s *Service) handleSubmission(w http.ResponseWriter, r *http.Request) {
	login, reviewer, ok := s.currentUser(r)
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/submissions/")
	if strings.HasSuffix(rest, "/review") {
		id := strings.TrimSuffix(rest, "/review")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !reviewer {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.handleReview(w, r, id, login)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var sub Submission
	if err := s.getJSON(bucketSubmissions, rest, &sub); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if sub.AuthorLogin != login && !reviewer {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Service) handleReview(w http.ResponseWriter, r *http.Request, id, login string) {
	var body struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		http.Error(w, "JSON 无效："+err.Error(), http.StatusBadRequest)
		return
	}
	decision := strings.ToLower(strings.TrimSpace(body.Decision))
	if decision != "approve" && decision != "reject" {
		http.Error(w, "decision 必须是 approve 或 reject", http.StatusBadRequest)
		return
	}
	var sub Submission
	if err := s.getJSON(bucketSubmissions, id, &sub); err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if sub.Status != "pending" {
		http.Error(w, "该提交已处理", http.StatusConflict)
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if sub.FirstReviewedAt == "" {
		sub.FirstReviewedAt = time.Now().UTC().Format(time.RFC3339)
	}
	for _, rv := range sub.Reviews {
		if rv.Reviewer == login && rv.Decision == decision {
			http.Error(w, "你已经对此提交做过相同决定", http.StatusConflict)
			return
		}
	}
	sub.Reviews = append(sub.Reviews, Review{
		Reviewer: login, Decision: decision, Reason: reason,
		At: time.Now().UTC().Format(time.RFC3339),
	})
	if decision == "reject" {
		sub.Status = "rejected"
	} else if approvals := distinctApprovals(sub.Reviews); approvals >= s.requiredApprovals() {
		dst := filepath.Join(s.opts.PublicDir, "plugins", sub.PluginID+"-"+sub.Version+".zip")
		src := sub.ZipPath
		if src == "" {
			// ZipPath 不进 JSON/数据库；按提交 ID 从隔离区恢复。
			src = filepath.Join(s.opts.DataDir, "quarantine", id+".zip")
		}
		if sub.Replace {
			// 先归档当前公开包，替换失败也能恢复。
			if _, err := os.Stat(dst); err != nil {
				http.Error(w, "当前公开包不存在，拒绝替换："+err.Error(), http.StatusConflict)
				return
			}
			archiveDir := filepath.Join(s.opts.PublicDir, "replaced")
			if err := os.MkdirAll(archiveDir, 0o755); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			suffix := sub.PreviousSHA256
			if len(suffix) > 12 {
				suffix = suffix[:12]
			}
			archive := filepath.Join(archiveDir, sub.PluginID+"-"+sub.Version+"-"+suffix+".zip")
			if err := copyFile(dst, archive); err != nil {
				http.Error(w, "归档旧插件包失败："+err.Error(), http.StatusInternalServerError)
				return
			}
			sub.ReplacedArchive = archive
		}
		if err := copyFile(src, dst); err != nil {
			http.Error(w, "复制插件包失败："+err.Error(), http.StatusInternalServerError)
			return
		}
		sub.Status = "approved"
		sub.PublicPath = dst
		if err := s.appendPending(sub); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if err := s.putJSON(bucketSubmissions, id, sub); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_ = s.audit(login, "review:"+decision, id, reason)
	writeJSON(w, http.StatusOK, sub)
}

func (s *Service) handleAudit(w http.ResponseWriter, r *http.Request) {
	_, reviewer, ok := s.currentUser(r)
	if !ok || !reviewer {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	entries := make([]AuditEntry, 0)
	_ = s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(bucketAudit))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var e AuditEntry
			if json.Unmarshal(v, &e) == nil {
				entries = append(entries, e)
			}
			return nil
		})
	})
	writeJSON(w, http.StatusOK, entries)
}

func (s *Service) handleQueue(w http.ResponseWriter, r *http.Request) {
	_, reviewer, ok := s.currentUser(r)
	if !ok || !reviewer {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	list, err := s.listSubmissions("", true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	now := time.Now()
	out := make([]map[string]interface{}, 0)
	for _, sub := range list {
		if sub.Status != "pending" {
			continue
		}
		created, _ := time.Parse(time.RFC3339, sub.CreatedAt)
		due, _ := time.Parse(time.RFC3339, sub.DueAt)
		out = append(out, map[string]interface{}{
			"id": sub.ID, "plugin_id": sub.PluginID, "version": sub.Version,
			"author_login": sub.AuthorLogin, "created_at": sub.CreatedAt, "due_at": sub.DueAt,
			"age_seconds": int(now.Sub(created).Seconds()),
			"overdue":     !due.IsZero() && now.After(due),
			"approvals":   distinctApprovals(sub.Reviews),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["created_at"].(string) < out[j]["created_at"].(string)
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handleMetrics(w http.ResponseWriter, r *http.Request) {
	_, reviewer, ok := s.currentUser(r)
	if !ok || !reviewer {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	list, err := s.listSubmissions("", true)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	now := time.Now()
	pending, overdue, reviewed := 0, 0, 0
	var oldest time.Duration
	var totalReview time.Duration
	for _, sub := range list {
		created, _ := time.Parse(time.RFC3339, sub.CreatedAt)
		if sub.Status == "pending" {
			pending++
			if age := now.Sub(created); age > oldest {
				oldest = age
			}
			if due, _ := time.Parse(time.RFC3339, sub.DueAt); !due.IsZero() && now.After(due) {
				overdue++
			}
		}
		if sub.FirstReviewedAt != "" {
			first, _ := time.Parse(time.RFC3339, sub.FirstReviewedAt)
			if !created.IsZero() && !first.IsZero() {
				reviewed++
				totalReview += first.Sub(created)
			}
		}
	}
	avg := time.Duration(0)
	if reviewed > 0 {
		avg = totalReview / time.Duration(reviewed)
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"pending": pending, "overdue": overdue,
		"oldest_seconds":     int(oldest.Seconds()),
		"reviewed":           reviewed,
		"avg_review_seconds": int(avg.Seconds()),
		"sla_seconds":        int(s.opts.ReviewSLA.Seconds()),
	})
}

// ---- auth ----

func (s *Service) currentUser(r *http.Request) (login string, reviewer bool, ok bool) {
	if tok := bearerToken(r); tok != "" && s.opts.AdminToken != "" &&
		subtle.ConstantTimeCompare([]byte(tok), []byte(s.opts.AdminToken)) == 1 {
		return "admin", true, true
	}
	login = s.sessionLogin(r)
	if login == "" {
		return "", false, false
	}
	return login, s.isMaintainer(login), true
}

func (s *Service) requiredApprovals() int {
	if s.opts.RequiredApprovals > 0 {
		return s.opts.RequiredApprovals
	}
	return 1
}

func distinctApprovals(reviews []Review) int {
	seen := map[string]bool{}
	for _, rv := range reviews {
		if rv.Decision == "approve" {
			seen[rv.Reviewer] = true
		}
	}
	return len(seen)
}

func (s *Service) isMaintainer(login string) bool {
	for _, m := range s.opts.Maintainers {
		if strings.EqualFold(strings.TrimSpace(m), login) {
			return true
		}
	}
	return false
}

func bearerToken(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (s *Service) setSession(w http.ResponseWriter, login string) {
	exp := time.Now().Add(sessionTTL).Unix()
	payload := fmt.Sprintf("%s|%d", login, exp)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(payload))
	value := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	http.SetCookie(w, &http.Cookie{
		Name: "w7h_session", Value: value, Path: "/", HttpOnly: true,
		Secure:   strings.HasPrefix(s.opts.BaseURL, "https://"),
		SameSite: http.SameSiteLaxMode, MaxAge: int(sessionTTL.Seconds()),
	})
}

func (s *Service) sessionLogin(r *http.Request) string {
	c, err := r.Cookie("w7h_session")
	if err != nil {
		return ""
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ""
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return ""
	}
	fields := strings.Split(string(payload), "|")
	if len(fields) != 2 {
		return ""
	}
	var exp int64
	fmt.Sscan(fields[1], &exp)
	if time.Now().Unix() > exp {
		return ""
	}
	return fields[0]
}

func (s *Service) handleGitHubStart(w http.ResponseWriter, r *http.Request) {
	if s.opts.GitHubID == "" || s.opts.GitHubSecret == "" {
		http.Error(w, "未配置 GitHub OAuth", http.StatusNotFound)
		return
	}
	state := randomHex(16)
	http.SetCookie(w, &http.Cookie{Name: "w7h_oauth_state", Value: state, Path: "/auth/github", HttpOnly: true, MaxAge: 600})
	redirect := strings.TrimRight(s.opts.BaseURL, "/") + "/auth/github/callback"
	q := url.Values{}
	q.Set("client_id", s.opts.GitHubID)
	q.Set("redirect_uri", redirect)
	q.Set("scope", "read:user")
	q.Set("state", state)
	http.Redirect(w, r, githubOAuthAuthorizeURL+"?"+q.Encode(), http.StatusFound)
}

func (s *Service) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	if s.opts.GitHubID == "" || s.opts.GitHubSecret == "" {
		http.Error(w, "未配置 GitHub OAuth", http.StatusNotFound)
		return
	}
	c, err := r.Cookie("w7h_oauth_state")
	if err != nil || c.Value == "" || c.Value != r.URL.Query().Get("state") {
		http.Error(w, "state 校验失败", http.StatusBadRequest)
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		http.Error(w, "缺少 code", http.StatusBadRequest)
		return
	}
	redirect := strings.TrimRight(s.opts.BaseURL, "/") + "/auth/github/callback"
	token, err := exchangeGitHubCode(r.Context(), s.opts.GitHubID, s.opts.GitHubSecret, code, redirect)
	if err != nil {
		http.Error(w, "GitHub 登录失败："+err.Error(), http.StatusBadGateway)
		return
	}
	login, err := githubLogin(r.Context(), token)
	if err != nil {
		http.Error(w, "GitHub 用户读取失败："+err.Error(), http.StatusBadGateway)
		return
	}
	_ = s.putJSON(bucketUsers, strings.ToLower(login), map[string]string{
		"login": login, "last_seen": time.Now().UTC().Format(time.RFC3339),
	})
	log.Printf("github oauth login: %s", login)
	s.setSession(w, login)
	http.Redirect(w, r, "/", http.StatusFound)
}

func exchangeGitHubCode(ctx context.Context, id, secret, code, redirect string) (string, error) {
	form := url.Values{}
	form.Set("client_id", id)
	form.Set("client_secret", secret)
	form.Set("code", code)
	form.Set("redirect_uri", redirect)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, githubOAuthTokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := registryHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("GitHub 未返回 token：%s", out.Error)
	}
	return out.AccessToken, nil
}

func githubLogin(ctx context.Context, token string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, githubAPIUserURL, nil)
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := registryHTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var u struct {
		Login string `json:"login"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&u); err != nil {
		return "", err
	}
	if strings.TrimSpace(u.Login) == "" {
		return "", errors.New("GitHub 返回空 login")
	}
	return u.Login, nil
}

// ---- storage helpers ----

func (s *Service) putJSON(bucket, key string, v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(bucket)).Put([]byte(key), data)
	})
}

func (s *Service) getJSON(bucket, key string, v interface{}) error {
	return s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket([]byte(bucket)).Get([]byte(key))
		if data == nil {
			return bolt.ErrBucketNotFound
		}
		return json.Unmarshal(data, v)
	})
}

func (s *Service) listSubmissions(login string, reviewer bool) ([]Submission, error) {
	out := make([]Submission, 0)
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(bucketSubmissions)).ForEach(func(k, v []byte) error {
			var sub Submission
			if json.Unmarshal(v, &sub) != nil {
				return nil
			}
			if reviewer || sub.AuthorLogin == login {
				out = append(out, sub)
			}
			return nil
		})
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, err
}

func (s *Service) audit(actor, action, target, detail string) error {
	e := AuditEntry{At: time.Now().UTC().Format(time.RFC3339), Actor: actor, Action: action, Target: target, Detail: detail}
	key := fmt.Sprintf("%d-%s", time.Now().UnixNano(), randomHex(4))
	return s.putJSON(bucketAudit, key, e)
}

func (s *Service) loadPublicIndex() (*plugin.Index, error) {
	raw, err := os.ReadFile(filepath.Join(s.opts.PublicDir, "index.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	idx, _, err := plugin.ParseIndex(raw)
	if err != nil {
		return nil, fmt.Errorf("官方索引解析失败：%w", err)
	}
	return idx, nil
}

func (s *Service) appendPending(sub Submission) error {
	path := filepath.Join(s.opts.PublicDir, "pending.json")
	var list []map[string]string
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &list)
	}
	download := strings.TrimRight(s.opts.PublicURL, "/") + "/plugins/" + sub.PluginID + "-" + sub.Version + ".zip"
	entry := map[string]string{
		"id": sub.PluginID, "version": sub.Version, "sha256": sub.SHA256, "download": download,
	}
	if sub.Replace {
		entry["replace"] = "true"
		entry["previous_sha256"] = sub.PreviousSHA256
		entry["reason"] = sub.ReplaceReason
	}
	list = append(list, entry)
	data, _ := json.MarshalIndent(list, "", "  ")
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}

func newID() string {
	return time.Now().UTC().Format("20060102-150405") + "-" + randomHex(4)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func saveUpload(src multipart.File, dst string, limit int64) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, io.LimitReader(src, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n > limit {
		return fmt.Errorf("上传超过 %d MB 上限", limit>>20)
	}
	return nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
