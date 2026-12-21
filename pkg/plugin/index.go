package plugin

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"win7harness/internal/core"
)

const (
	// IndexFile 是市场索引的固定文件名。
	IndexFile = "index.json"
	// IndexSignatureFile 是索引签名文件的固定文件名。
	IndexSignatureFile = "index.sig.json"
	// IndexMetaFile 保存条件请求与验签状态。
	IndexMetaFile = "meta.json"
	// IndexSchemaVersion 是索引结构版本。
	IndexSchemaVersion = 1
	// IndexSignatureSchemaVersion 是索引签名结构版本。
	IndexSignatureSchemaVersion = 1
	// MaxIndexBytes 防止解析超大索引。
	MaxIndexBytes int64 = 4 << 20
	// DefaultIndexTimeout 是单次索引检查的默认超时。
	DefaultIndexTimeout = 10 * time.Second
	// OfficialIndexKeyID 是官方索引公钥的保留 key_id。
	OfficialIndexKeyID = "official"
)

// DefaultIndexURL 是官方插件索引；构建可用 -ldflags -X 覆盖。
// 用户可显式配置私有源地址；空值不会触发联网。
var DefaultIndexURL = "https://raw.githubusercontent.com/zarakane1337-arch/WIN7Harness-Official-Plugins/main/registry/index.json"

// MirrorDownloadURL 把官方 GitHub raw 下载地址换成 Gitee 镜像地址。
// 非官方地址返回空：调用方只对可映射的地址做回退，不会把私有源发到镜像。
// 插件生态迁移至独立官方插件仓库后国内镜像暂缓，待新 Gitee 镜像仓库建立后恢复；当前始终返回空。
func MirrorDownloadURL(raw string) string {
	return ""
}

// DefaultIndexMirrorURL 是官方索引的国内镜像；只在默认源网络失败时尝试。
// 内容仍必须通过同一把官方 Ed25519 公钥验签。
// 国内镜像暂缓，待新 Gitee 镜像仓库建立后补；当前为空表示不启用镜像回退。
var DefaultIndexMirrorURL = ""

// OfficialIndexPubkey 是官方索引公钥（base64 原始 32 字节）。
// 对应私钥只保存在本机 keys/ 或发布密钥库中，不提交到仓库。
// 校验失败或为空时，官方索引不会被信任；私有源公钥仍可显式导入。
var OfficialIndexPubkey = "H4n6JOUBpbBP31G+P6QGX2VK2L3iKuPl8WfHGtSRiC4="

// Index 是市场索引的顶层结构。
type Index struct {
	SchemaVersion int           `json:"schema_version"`
	GeneratedAt   string        `json:"generated_at,omitempty"`
	Plugins       []IndexPlugin `json:"plugins"`
}

// IndexPlugin 是一个插件在索引中的条目。
type IndexPlugin struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Summary  string         `json:"summary,omitempty"`
	Author   string         `json:"author,omitempty"`
	Homepage string         `json:"homepage,omitempty"`
	Tags     []string       `json:"tags,omitempty"`
	Versions []IndexVersion `json:"versions"`
}

// IndexVersion 是一个可安装版本。
type IndexVersion struct {
	Version       string       `json:"version"`
	MinAppVersion string       `json:"min_app_version"`
	Download      string       `json:"download"`
	SHA256        string       `json:"sha256"`
	Size          int64        `json:"size,omitempty"`
	Permissions   []string     `json:"permissions,omitempty"`
	Dependencies  []Dependency `json:"dependencies,omitempty"`
	AuthorPubkey  string       `json:"author_pubkey"`
	PublishedAt   string       `json:"published_at,omitempty"`
	Yanked        bool         `json:"yanked,omitempty"`
}

// IndexSignature 是 index.sig.json 的结构。
type IndexSignature struct {
	SchemaVersion int    `json:"schema_version"`
	KeyID         string `json:"key_id"`
	IndexSHA256   string `json:"index_sha256"`
	Signature     string `json:"signature"`
}

// IndexMeta 是索引缓存的元数据。
type IndexMeta struct {
	URL          string    `json:"url"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"last_modified,omitempty"`
	FetchedAt    time.Time `json:"fetched_at"`
	Verified     bool      `json:"verified"`
	KeyID        string    `json:"key_id,omitempty"`
}

// IndexStatus 是一次索引读取的结果摘要，供 UI/日志使用。
type IndexStatus struct {
	URL       string    `json:"url,omitempty"`
	FetchedAt time.Time `json:"fetched_at,omitempty"`
	FromCache bool      `json:"from_cache"`
	Stale     bool      `json:"stale"`
	Offline   bool      `json:"offline"`
	Verified  bool      `json:"verified"`
	KeyID     string    `json:"key_id,omitempty"`
	Count     int       `json:"count"`
	Warning   string    `json:"warning,omitempty"`
}

// IndexOptions 控制一次索引读取。
type IndexOptions struct {
	URL          string
	SignatureURL string
	// Keys 非空时覆盖配置里的公钥；key_id -> base64 原始 32 字节。
	Keys map[string]string
	// AllowUnsigned 明确允许无签名/未知 key 的索引；默认 false，即强制签名。
	AllowUnsigned bool
	Timeout       time.Duration
	HTTPClient    *http.Client
	// Force 跳过 If-None-Match/If-Modified-Since，强制重新下载。
	Force bool
}

// DefaultIndexOptions 返回安全默认值：强制签名、10 秒超时。
func DefaultIndexOptions() IndexOptions {
	return IndexOptions{Timeout: DefaultIndexTimeout}
}

// CachedIndex 是本地缓存及其签名/元数据。
type CachedIndex struct {
	Index     *Index
	Raw       []byte
	Signature *IndexSignature
	Meta      IndexMeta
	Warnings  []string
}

// TrustedIndexKeys 合并官方公钥与配置里的私有源公钥。
// official 为保留 key_id，配置里的同名项会被忽略。
func TrustedIndexKeys(cfg *core.Config) map[string]string {
	out := make(map[string]string)
	if strings.TrimSpace(OfficialIndexPubkey) != "" {
		out[OfficialIndexKeyID] = strings.TrimSpace(OfficialIndexPubkey)
	}
	if cfg != nil {
		for _, k := range cfg.PluginIndexKeys {
			id := strings.TrimSpace(k.KeyID)
			pub := strings.TrimSpace(k.Pubkey)
			if id == "" || pub == "" || strings.EqualFold(id, OfficialIndexKeyID) {
				continue
			}
			if _, exists := out[id]; exists {
				continue
			}
			out[id] = pub
		}
	}
	return out
}

// IndexSignatureURL 从索引地址推导签名地址：
// index.json -> index.sig.json；其他文件名追加 .sig.json。
func IndexSignatureURL(indexURL string) string {
	u, err := url.Parse(strings.TrimSpace(indexURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	if strings.HasSuffix(u.Path, IndexFile) {
		u.Path = strings.TrimSuffix(u.Path, IndexFile) + IndexSignatureFile
	} else {
		u.Path += ".sig.json"
	}
	return u.String()
}

// FetchIndex 读取索引，优先使用条件请求与本地缓存。
// 网络/服务端失败时回退到上次缓存（缓存必须已验签，除非 AllowUnsigned）。
func FetchIndex(ctx context.Context, cfg *core.Config, opts IndexOptions) (*Index, IndexStatus, error) {
	target := strings.TrimSpace(opts.URL)
	if target == "" && cfg != nil {
		target = strings.TrimSpace(cfg.PluginIndexURL)
	}
	if target == "" {
		// 核心层也遵循默认官方源；调用方仍可用 opts.URL 覆盖私有源。
		target = strings.TrimSpace(DefaultIndexURL)
	}
	if target == "" {
		return nil, IndexStatus{}, errors.New("未配置插件索引地址")
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, IndexStatus{URL: target}, fmt.Errorf("索引地址必须是 http(s) URL：%s", target)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultIndexTimeout
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	client := opts.HTTPClient
	if client == nil {
		client = core.NetworkHTTPClient(timeout)
	}
	keys := opts.Keys
	if keys == nil {
		keys = TrustedIndexKeys(cfg)
	}

	cached, cacheErr := LoadCachedIndex()
	if cached != nil {
		verifyCachedIndex(cached, keys)
	}

	if cfg != nil && cfg.OfflineMode {
		return indexFallback(cached, cacheErr, target,
			errors.New("离线模式：不发起索引请求"), !opts.AllowUnsigned, true)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, IndexStatus{URL: target}, err
	}
	if !opts.Force && cached != nil && strings.TrimSpace(cached.Meta.URL) == target {
		if cached.Meta.ETag != "" {
			req.Header.Set("If-None-Match", cached.Meta.ETag)
		}
		if cached.Meta.LastModified != "" {
			req.Header.Set("If-Modified-Since", cached.Meta.LastModified)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return indexFallback(cached, cacheErr, target, err, !opts.AllowUnsigned, true)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified:
		if cached == nil {
			return nil, IndexStatus{URL: target, Offline: true}, errors.New("索引返回 304，但本地没有可用缓存")
		}
		if !opts.AllowUnsigned && !cached.Meta.Verified {
			return nil, IndexStatus{URL: target}, errors.New("索引返回 304，但本地缓存未通过验签")
		}
		st := statusFromCache(cached)
		st.Warning = "索引未变化（304），使用本地缓存"
		return cached.Index, st, nil
	case http.StatusOK:
		// continue
	default:
		return indexFallback(cached, cacheErr, target,
			fmt.Errorf("索引请求失败：HTTP %d", resp.StatusCode), !opts.AllowUnsigned, false)
	}

	raw, err := readLimitedBody(resp.Body, MaxIndexBytes)
	if err != nil {
		return indexFallback(cached, cacheErr, target, fmt.Errorf("读取索引失败：%w", err), !opts.AllowUnsigned, true)
	}

	sigURL := strings.TrimSpace(opts.SignatureURL)
	if sigURL == "" {
		sigURL = IndexSignatureURL(target)
	}
	var rawSig []byte
	var sig *IndexSignature
	warnings := make([]string, 0, 2)
	if sigURL != "" {
		rawSig, sig, err = fetchIndexSignature(ctx, client, sigURL)
		if err != nil && !errors.Is(err, errIndexSignatureMissing) {
			if !opts.AllowUnsigned {
				return indexFallback(cached, cacheErr, target,
					fmt.Errorf("索引签名获取失败：%w", err), true, true)
			}
			warnings = append(warnings, "索引签名获取失败，已按未验证来源处理："+err.Error())
		}
	}

	verified := false
	keyID := ""
	if sig != nil {
		keyID, err = VerifyIndexSignature(raw, sig, keys)
		if err != nil {
			return indexFallback(cached, cacheErr, target,
				fmt.Errorf("索引验签失败：%w", err), true, false)
		}
		verified = true
	} else if !opts.AllowUnsigned {
		return indexFallback(cached, cacheErr, target,
			fmt.Errorf("索引缺少签名（%s）", IndexSignatureFile), true, false)
	} else {
		warnings = append(warnings, "索引未签名（开发模式）")
	}

	idx, parseWarnings, err := ParseIndex(raw)
	if err != nil {
		return indexFallback(cached, cacheErr, target,
			fmt.Errorf("索引解析失败：%w", err), !opts.AllowUnsigned, false)
	}
	warnings = append(warnings, parseWarnings...)

	meta := IndexMeta{
		URL:          target,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		FetchedAt:    time.Now(),
		Verified:     verified,
		KeyID:        keyID,
	}
	if err := SaveIndexCache(raw, rawSig, meta); err != nil {
		warnings = append(warnings, "索引缓存写入失败："+err.Error())
	}
	return idx, IndexStatus{
		URL:       target,
		FetchedAt: meta.FetchedAt,
		Verified:  verified,
		KeyID:     keyID,
		Count:     len(idx.Plugins),
		Warning:   strings.Join(warnings, "；"),
	}, nil
}

func indexFallback(cached *CachedIndex, cacheErr error, target string, cause error, requireVerified, offline bool) (*Index, IndexStatus, error) {
	if cached != nil && (!requireVerified || cached.Meta.Verified) {
		st := statusFromCache(cached)
		st.Stale = true
		st.Offline = offline
		st.Warning = "索引请求失败，使用上次缓存：" + cause.Error()
		if len(cached.Warnings) > 0 {
			st.Warning += "；" + strings.Join(cached.Warnings, "；")
		}
		return cached.Index, st, nil
	}
	if cacheErr != nil {
		return nil, IndexStatus{URL: target, Offline: offline},
			fmt.Errorf("%v；本地缓存不可用：%v", cause, cacheErr)
	}
	return nil, IndexStatus{URL: target, Offline: offline}, cause
}

// LoadCachedIndex 读取本地缓存；没有缓存时返回 (nil, nil)。
func LoadCachedIndex() (*CachedIndex, error) {
	dir := IndexDir()
	raw, err := os.ReadFile(filepath.Join(dir, IndexFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if int64(len(raw)) > MaxIndexBytes {
		return nil, fmt.Errorf("缓存索引超过 %d 字节", MaxIndexBytes)
	}
	idx, warnings, err := ParseIndex(raw)
	if err != nil {
		return nil, err
	}
	var sig *IndexSignature
	if data, err := os.ReadFile(filepath.Join(dir, IndexSignatureFile)); err == nil && len(data) > 0 {
		if parsed, perr := ParseIndexSignature(data); perr == nil {
			sig = parsed
		} else {
			warnings = append(warnings, "缓存签名无效："+perr.Error())
		}
	}
	var meta IndexMeta
	if data, err := os.ReadFile(filepath.Join(dir, IndexMetaFile)); err == nil {
		if err := json.Unmarshal(data, &meta); err != nil {
			warnings = append(warnings, "缓存元数据损坏："+err.Error())
		}
	}
	return &CachedIndex{Index: idx, Raw: raw, Signature: sig, Meta: meta, Warnings: warnings}, nil
}

// SaveIndexCache 原子写入索引、签名与元数据。
func SaveIndexCache(rawIndex, rawSig []byte, meta IndexMeta) error {
	if len(rawIndex) == 0 {
		return errors.New("索引为空")
	}
	dir := IndexDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := core.WriteFileAtomic(filepath.Join(dir, IndexFile), rawIndex, 0o600); err != nil {
		return err
	}
	sigPath := filepath.Join(dir, IndexSignatureFile)
	if len(rawSig) > 0 {
		if err := core.WriteFileAtomic(sigPath, rawSig, 0o600); err != nil {
			return err
		}
	} else {
		_ = os.Remove(sigPath)
	}
	meta.URL = strings.TrimSpace(meta.URL)
	meta.ETag = strings.TrimSpace(meta.ETag)
	meta.LastModified = strings.TrimSpace(meta.LastModified)
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return core.WriteFileAtomic(filepath.Join(dir, IndexMetaFile), data, 0o600)
}

// IndexStatusFromCache 返回缓存索引的摘要；没有缓存时返回 os.ErrNotExist。
func IndexStatusFromCache() (IndexStatus, error) {
	c, err := LoadCachedIndex()
	if err != nil {
		return IndexStatus{}, err
	}
	if c == nil {
		return IndexStatus{}, os.ErrNotExist
	}
	return statusFromCache(c), nil
}

// IndexStatusFromCached 返回已加载缓存的摘要。
func IndexStatusFromCached(c *CachedIndex) IndexStatus { return statusFromCache(c) }

// LoadVerifiedCachedIndex 读取缓存并在有签名时验签。
// allowUnsigned 为 false（默认）时，无签名缓存视为不可用。
func LoadVerifiedCachedIndex(keys map[string]string, allowUnsigned bool) (*CachedIndex, error) {
	c, err := LoadCachedIndex()
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, nil
	}
	verifyCachedIndex(c, keys)
	if c.Signature == nil {
		if !allowUnsigned {
			return nil, errors.New("索引缓存缺少签名")
		}
		return c, nil
	}
	if !c.Meta.Verified {
		msg := "索引缓存验签失败"
		if len(c.Warnings) > 0 {
			msg += "：" + strings.Join(c.Warnings, "；")
		}
		return nil, errors.New(msg)
	}
	return c, nil
}

func statusFromCache(c *CachedIndex) IndexStatus {
	if c == nil {
		return IndexStatus{FromCache: true}
	}
	st := IndexStatus{
		URL:       c.Meta.URL,
		FetchedAt: c.Meta.FetchedAt,
		FromCache: true,
		Verified:  c.Meta.Verified,
		KeyID:     c.Meta.KeyID,
	}
	if c.Index != nil {
		st.Count = len(c.Index.Plugins)
	}
	if len(c.Warnings) > 0 {
		st.Warning = strings.Join(c.Warnings, "；")
	}
	return st
}

func verifyCachedIndex(c *CachedIndex, keys map[string]string) {
	if c == nil {
		return
	}
	c.Meta.Verified = false
	c.Meta.KeyID = ""
	if c.Signature == nil {
		return
	}
	keyID, err := VerifyIndexSignature(c.Raw, c.Signature, keys)
	if err != nil {
		c.Warnings = append(c.Warnings, "缓存签名校验失败："+err.Error())
		return
	}
	c.Meta.Verified = true
	c.Meta.KeyID = keyID
}

// ParseIndex 严格解析索引；单个条目的坏字段跳过并记录，不拖垮整个索引。
func ParseIndex(data []byte) (*Index, []string, error) {
	if len(data) == 0 {
		return nil, nil, errors.New("索引为空")
	}
	if int64(len(data)) > MaxIndexBytes {
		return nil, nil, fmt.Errorf("索引超过 %d 字节", MaxIndexBytes)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, nil, fmt.Errorf("索引解析失败：%w", err)
	}
	warnings := make([]string, 0)
	known := map[string]bool{"schema_version": true, "generated_at": true, "plugins": true}
	for k := range top {
		if !known[k] {
			warnings = append(warnings, "未知索引字段："+k)
		}
	}

	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, nil, fmt.Errorf("索引解析失败：%w", err)
	}
	if idx.SchemaVersion != IndexSchemaVersion {
		return nil, nil, fmt.Errorf("schema_version=%d 不受支持（期望 %d）", idx.SchemaVersion, IndexSchemaVersion)
	}

	seen := make(map[string]bool, len(idx.Plugins))
	out := make([]IndexPlugin, 0, len(idx.Plugins))
	for _, p := range idx.Plugins {
		id := strings.TrimSpace(p.ID)
		if !idPattern.MatchString(id) {
			warnings = append(warnings, fmt.Sprintf("插件 ID 不合法，已跳过：%q", p.ID))
			continue
		}
		if seen[id] {
			warnings = append(warnings, "重复插件 ID，已跳过："+id)
			continue
		}
		p.ID = id
		p.Name = strings.TrimSpace(p.Name)
		p.Summary = strings.TrimSpace(p.Summary)
		p.Author = strings.TrimSpace(p.Author)
		p.Homepage = strings.TrimSpace(p.Homepage)
		if err := checkText("name", p.Name, nameMax, true); err != nil {
			warnings = append(warnings, fmt.Sprintf("插件 %s：%v，已跳过", id, err))
			continue
		}
		if err := checkText("summary", p.Summary, descMax, false); err != nil {
			warnings = append(warnings, fmt.Sprintf("插件 %s：%v，已跳过", id, err))
			continue
		}
		if err := checkText("author", p.Author, authorMax, false); err != nil {
			warnings = append(warnings, fmt.Sprintf("插件 %s：%v，已跳过", id, err))
			continue
		}
		if p.Homepage != "" {
			if !strings.HasPrefix(strings.ToLower(p.Homepage), "https://") || utf8.RuneCountInString(p.Homepage) > homepageMax {
				warnings = append(warnings, "插件 "+id+"：homepage 必须是 https 且不超过长度限制，已跳过")
				continue
			}
		}
		if len(p.Tags) > tagCountMax {
			warnings = append(warnings, "插件 "+id+"：tags 超过上限，已跳过")
			continue
		}
		tagsOK := true
		for i, t := range p.Tags {
			t = strings.TrimSpace(t)
			if t == "" || utf8.RuneCountInString(t) > tagLenMax {
				tagsOK = false
				break
			}
			p.Tags[i] = t
		}
		if !tagsOK {
			warnings = append(warnings, "插件 "+id+"：tag 非法，已跳过")
			continue
		}
		vers, vw := validateIndexVersions(id, p.Versions)
		warnings = append(warnings, vw...)
		if len(vers) == 0 {
			warnings = append(warnings, "插件 "+id+"：没有有效版本，已跳过")
			continue
		}
		p.Versions = vers
		seen[id] = true
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	idx.Plugins = out
	return &idx, warnings, nil
}

func validateIndexVersions(id string, in []IndexVersion) ([]IndexVersion, []string) {
	out := make([]IndexVersion, 0, len(in))
	warnings := make([]string, 0)
	seen := make(map[string]bool, len(in))
	for _, v := range in {
		raw := strings.TrimSpace(v.Version)
		if raw == "" {
			warnings = append(warnings, "插件 "+id+"：版本为空，已跳过")
			continue
		}
		if _, err := parseSemver(raw); err != nil {
			warnings = append(warnings, fmt.Sprintf("插件 %s：版本 %q 不合法，已跳过", id, raw))
			continue
		}
		key := strings.ToLower(raw)
		if seen[key] {
			warnings = append(warnings, fmt.Sprintf("插件 %s：重复版本 %s，已跳过", id, raw))
			continue
		}
		minApp := strings.TrimSpace(v.MinAppVersion)
		if minApp == "" {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：缺少 min_app_version，已跳过", id, raw))
			continue
		}
		if _, err := parseSemver(minApp); err != nil {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：min_app_version 不合法，已跳过", id, raw))
			continue
		}
		dl := strings.TrimSpace(v.Download)
		u, err := url.Parse(dl)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：下载地址必须是 http(s)，已跳过", id, raw))
			continue
		}
		sum := strings.ToLower(strings.TrimSpace(v.SHA256))
		if len(sum) != 64 {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：sha256 长度不对，已跳过", id, raw))
			continue
		}
		if _, err := hex.DecodeString(sum); err != nil {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：sha256 不是十六进制，已跳过", id, raw))
			continue
		}
		if v.Size < 0 {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：size 不能为负，已跳过", id, raw))
			continue
		}
		perms, ok := normalizeIndexPermissions(v.Permissions)
		if !ok {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：权限不合法，已跳过", id, raw))
			continue
		}
		deps, ok := normalizeIndexDependencies(v.Dependencies)
		if !ok {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：依赖不合法，已跳过", id, raw))
			continue
		}
		v.Dependencies = deps
		pub := strings.TrimSpace(v.AuthorPubkey)
		if b, err := base64.StdEncoding.DecodeString(pub); err != nil || len(b) != ed25519.PublicKeySize {
			warnings = append(warnings, fmt.Sprintf("插件 %s %s：author_pubkey 非法，已跳过", id, raw))
			continue
		}
		v.Version = raw
		v.MinAppVersion = minApp
		v.Download = dl
		v.SHA256 = sum
		v.Permissions = perms
		v.AuthorPubkey = pub
		seen[key] = true
		out = append(out, v)
	}
	return out, warnings
}

func normalizeIndexDependencies(in []Dependency) ([]Dependency, bool) {
	if len(in) == 0 {
		return nil, true
	}
	if len(in) > depsMax {
		return nil, false
	}
	out := make([]Dependency, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, d := range in {
		id := strings.TrimSpace(d.ID)
		version := strings.TrimSpace(d.Version)
		if !idPattern.MatchString(id) || !isValidRange(version) || seen[id] {
			return nil, false
		}
		seen[id] = true
		out = append(out, Dependency{ID: id, Version: version})
	}
	return out, true
}

func normalizeIndexPermissions(in []string) ([]string, bool) {
	if len(in) == 0 {
		return nil, true
	}
	if len(in) > permissionsMax {
		return nil, false
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, p := range in {
		p = strings.TrimSpace(p)
		if !permissionSet[p] || seen[p] {
			return nil, false
		}
		seen[p] = true
		out = append(out, p)
	}
	return out, true
}

// ParseIndexSignature 严格解析 index.sig.json。
func ParseIndexSignature(data []byte) (*IndexSignature, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("索引签名文件为空")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var sig IndexSignature
	if err := dec.Decode(&sig); err != nil {
		return nil, fmt.Errorf("索引签名解析失败：%w", err)
	}
	var extra interface{}
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("索引签名存在多余内容")
	}
	if sig.SchemaVersion != IndexSignatureSchemaVersion {
		return nil, fmt.Errorf("索引签名 schema_version=%d 不受支持", sig.SchemaVersion)
	}
	sig.KeyID = strings.TrimSpace(sig.KeyID)
	if sig.KeyID == "" {
		return nil, fmt.Errorf("索引签名缺少 key_id")
	}
	sig.IndexSHA256 = strings.ToLower(strings.TrimSpace(sig.IndexSHA256))
	if len(sig.IndexSHA256) != 64 {
		return nil, fmt.Errorf("索引签名 index_sha256 长度不对")
	}
	if _, err := hex.DecodeString(sig.IndexSHA256); err != nil {
		return nil, fmt.Errorf("索引签名 index_sha256 不是十六进制")
	}
	sig.Signature = strings.TrimSpace(sig.Signature)
	sigBytes, err := base64.StdEncoding.DecodeString(sig.Signature)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return nil, fmt.Errorf("索引签名值格式非法")
	}
	return &sig, nil
}

// VerifyIndexSignature 校验索引原始字节的 Ed25519 签名，返回命中的 key_id。
func VerifyIndexSignature(raw []byte, sig *IndexSignature, keys map[string]string) (string, error) {
	if sig == nil {
		return "", fmt.Errorf("索引签名文件为空")
	}
	pubB64, ok := keys[sig.KeyID]
	if !ok || strings.TrimSpace(pubB64) == "" {
		return "", fmt.Errorf("未知索引公钥：%s", sig.KeyID)
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("索引公钥 %s 格式非法", sig.KeyID)
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig.Signature))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return "", fmt.Errorf("索引签名值格式非法")
	}
	sum := sha256.Sum256(raw)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), sig.IndexSHA256) {
		return "", fmt.Errorf("索引哈希不匹配")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), raw, sigBytes) {
		return "", fmt.Errorf("索引签名不匹配")
	}
	return sig.KeyID, nil
}

// SelectVersion 返回满足 SemVer 约束的最高未撤回版本。
func SelectVersion(idx *Index, id, constraint string) (IndexVersion, bool) {
	if idx == nil {
		return IndexVersion{}, false
	}
	id = strings.TrimSpace(id)
	constraint = strings.TrimSpace(constraint)
	if constraint == "" {
		constraint = "*"
	}
	var best IndexVersion
	var bestV semver
	found := false
	for _, p := range idx.Plugins {
		if p.ID != id {
			continue
		}
		for _, v := range p.Versions {
			if v.Yanked || !matchesRange(v.Version, constraint) {
				continue
			}
			sv, err := parseSemver(v.Version)
			if err != nil {
				continue
			}
			if !found || compareSemver(sv, bestV) > 0 {
				best = v
				bestV = sv
				found = true
			}
		}
	}
	return best, found
}

// FindIndexPlugin 按 ID 查找索引条目。
func FindIndexPlugin(idx *Index, id string) (IndexPlugin, bool) {
	if idx == nil {
		return IndexPlugin{}, false
	}
	id = strings.TrimSpace(id)
	for _, p := range idx.Plugins {
		if p.ID == id {
			return p, true
		}
	}
	return IndexPlugin{}, false
}

// FindIndexVersion 按 ID 和精确版本查找条目。
func FindIndexVersion(idx *Index, id, version string) (IndexPlugin, IndexVersion, bool) {
	p, ok := FindIndexPlugin(idx, id)
	if !ok {
		return IndexPlugin{}, IndexVersion{}, false
	}
	version = strings.TrimSpace(version)
	for _, v := range p.Versions {
		if v.Version == version {
			return p, v, true
		}
	}
	return IndexPlugin{}, IndexVersion{}, false
}

// SelectCompatibleVersion 返回满足当前 Harness 版本的最高未撤回版本。
func SelectCompatibleVersion(idx *Index, id, constraint string) (IndexVersion, bool) {
	if idx == nil {
		return IndexVersion{}, false
	}
	id = strings.TrimSpace(id)
	constraint = strings.TrimSpace(constraint)
	if constraint == "" {
		constraint = "*"
	}
	var best IndexVersion
	var bestV semver
	found := false
	for _, p := range idx.Plugins {
		if p.ID != id {
			continue
		}
		for _, v := range p.Versions {
			if v.Yanked || !v.Compatible() || !matchesRange(v.Version, constraint) {
				continue
			}
			sv, err := parseSemver(v.Version)
			if err != nil {
				continue
			}
			if !found || compareSemver(sv, bestV) > 0 {
				best = v
				bestV = sv
				found = true
			}
		}
	}
	return best, found
}

// CompareVersions 比较两个 SemVer；任一非法时返回 0。
func CompareVersions(a, b string) int {
	va, ea := parseSemver(a)
	vb, eb := parseSemver(b)
	if ea != nil || eb != nil {
		return 0
	}
	return compareSemver(va, vb)
}

// Compatible 判断版本要求是否满足当前 Harness。
func (v IndexVersion) Compatible() bool {
	return AppVersionSatisfies(core.Version, v.MinAppVersion)
}

func fetchIndexSignature(ctx context.Context, client *http.Client, sigURL string) ([]byte, *IndexSignature, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sigURL, nil)
	if err != nil {
		return nil, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil, errIndexSignatureMissing
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("索引签名请求失败：HTTP %d", resp.StatusCode)
	}
	raw, err := readLimitedBody(resp.Body, MaxManifestBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("读取索引签名失败：%w", err)
	}
	sig, err := ParseIndexSignature(raw)
	if err != nil {
		return nil, nil, err
	}
	return raw, sig, nil
}

var errIndexSignatureMissing = errors.New("索引签名不存在")

func readLimitedBody(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("响应超过 %d 字节", max)
	}
	return b, nil
}
