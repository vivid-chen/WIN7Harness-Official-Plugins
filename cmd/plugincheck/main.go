package main

import (
	"encoding/base64"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"win7harness/pkg/plugin"
)

type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type options struct {
	indexPath     string
	sigPath       string
	packagesDir   string
	keysFile      string
	keys          []string
	allowUnsigned bool
	offline       bool
	strict        bool
}

func main() {
	var keys stringList
	var o options
	flag.StringVar(&o.indexPath, "index", "index.json", "index.json 路径")
	flag.StringVar(&o.sigPath, "sig", "", "索引签名路径（默认 index.sig.json）")
	flag.StringVar(&o.packagesDir, "packages", "", "本地插件 ZIP 目录（默认索引所在目录）")
	flag.StringVar(&o.keysFile, "keys", "", "可信索引公钥文件，每行 key_id=BASE64")
	flag.Var(&keys, "key", "可信索引公钥 key_id=BASE64（可重复）")
	flag.BoolVar(&o.allowUnsigned, "allow-unsigned", false, "允许无签名索引/插件包（开发模式）")
	flag.BoolVar(&o.offline, "offline", false, "无网络模式；本工具始终只做本地校验")
	flag.BoolVar(&o.strict, "strict", true, "把索引里的坏条目/警告视为失败")
	flag.Parse()
	o.keys = keys
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
	fmt.Println("OK")
}

func run(o options) error {
	if strings.TrimSpace(o.indexPath) == "" {
		return fmt.Errorf("未指定 -index")
	}
	indexDir := filepath.Dir(o.indexPath)
	if o.sigPath == "" {
		o.sigPath = filepath.Join(indexDir, plugin.IndexSignatureFile)
	}
	if o.packagesDir == "" {
		o.packagesDir = indexDir
	}
	raw, err := os.ReadFile(o.indexPath)
	if err != nil {
		return fmt.Errorf("读取索引失败：%w", err)
	}
	idx, warnings, err := plugin.ParseIndex(raw)
	if err != nil {
		return fmt.Errorf("索引解析失败：%w", err)
	}
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "WARN:", w)
	}
	if len(warnings) > 0 && o.strict {
		return fmt.Errorf("索引存在 %d 个条目/字段问题（严格模式失败）", len(warnings))
	}

	keys, err := loadKeys(o)
	if err != nil {
		return err
	}
	sigRaw, sigErr := os.ReadFile(o.sigPath)
	if sigErr != nil {
		if !os.IsNotExist(sigErr) {
			return fmt.Errorf("读取索引签名失败：%w", sigErr)
		}
		if !o.allowUnsigned {
			return fmt.Errorf("索引缺少签名文件 %s；开发模式可显式 -allow-unsigned", o.sigPath)
		}
		fmt.Fprintln(os.Stderr, "WARN: 索引未签名（-allow-unsigned）")
	} else {
		sig, perr := plugin.ParseIndexSignature(sigRaw)
		if perr != nil {
			return fmt.Errorf("索引签名文件无效：%w", perr)
		}
		if len(keys) == 0 {
			return fmt.Errorf("索引有签名，但没有可信公钥；请用 -key/-keys 指定")
		}
		keyID, verr := plugin.VerifyIndexSignature(raw, sig, keys)
		if verr != nil {
			return fmt.Errorf("索引验签失败：%w", verr)
		}
		fmt.Printf("index signature OK (%s)\n", keyID)
	}

	errs := make([]string, 0)
	for _, p := range idx.Plugins {
		for _, v := range p.Versions {
			if err := checkPackage(idx, p, v, o); err != nil {
				errs = append(errs, fmt.Sprintf("%s %s: %v", p.ID, v.Version, err))
				continue
			}
			fmt.Printf("OK %s %s sha256=%s\n", p.ID, v.Version, shortHash(v.SHA256))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("发现 %d 个插件包问题：\n  - %s", len(errs), strings.Join(errs, "\n  - "))
	}
	return nil
}

func checkPackage(idx *plugin.Index, p plugin.IndexPlugin, v plugin.IndexVersion, o options) error {
	pkgPath, err := resolvePackage(v.Download, filepath.Dir(o.indexPath), o.packagesDir)
	if err != nil {
		return err
	}
	info, err := os.Stat(pkgPath)
	if err != nil || info.IsDir() {
		return fmt.Errorf("缺少本地包：%s（离线校验需要把 ZIP 放在包目录）", pkgPath)
	}
	if v.Size > 0 && info.Size() != v.Size {
		return fmt.Errorf("包大小不匹配：索引 %d，实际 %d", v.Size, info.Size())
	}
	got, err := plugin.ComputeFileSHA256(pkgPath)
	if err != nil {
		return fmt.Errorf("计算包哈希失败：%w", err)
	}
	if !strings.EqualFold(got, v.SHA256) {
		return fmt.Errorf("包 SHA256 不匹配：索引 %s，实际 %s", v.SHA256, got)
	}
	m, verified, fp, err := plugin.InspectPackage(pkgPath)
	if err != nil {
		return fmt.Errorf("插件包校验失败：%w", err)
	}
	if !verified && !o.allowUnsigned {
		return fmt.Errorf("插件包缺少作者签名（开发模式可 -allow-unsigned）")
	}
	if m.ID != p.ID || m.Version != v.Version {
		return fmt.Errorf("清单与索引不一致：%s %s", m.ID, m.Version)
	}
	if m.MinAppVersion != v.MinAppVersion {
		return fmt.Errorf("min_app_version 不一致：清单 %s，索引 %s", m.MinAppVersion, v.MinAppVersion)
	}
	if verified {
		pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(v.AuthorPubkey))
		if err != nil || len(pub) != 32 {
			return fmt.Errorf("索引 author_pubkey 非法")
		}
		if want := plugin.PublicKeyFingerprint(pub); !strings.EqualFold(want, fp) {
			return fmt.Errorf("作者公钥指纹不匹配：索引 %s，包 %s", want, fp)
		}
	}
	if !sameStringSet(m.Permissions, v.Permissions) {
		return fmt.Errorf("权限声明不一致：清单 %v，索引 %v", m.Permissions, v.Permissions)
	}
	if !sameDependencies(m.Dependencies, v.Dependencies) {
		return fmt.Errorf("依赖声明不一致：清单 %v，索引 %v", formatDeps(m.Dependencies), formatDeps(v.Dependencies))
	}
	for _, d := range m.Dependencies {
		if _, ok := plugin.SelectVersion(idx, d.ID, d.Version); !ok {
			return fmt.Errorf("依赖不可解：%s %s", d.ID, d.Version)
		}
	}
	if len(m.Runtime) > 0 {
		statuses := plugin.NewRuntimeChecker().Check(m.Runtime, "")
		for _, issue := range plugin.RuntimeIssues(statuses) {
			fmt.Fprintln(os.Stderr, "WARN: 运行时:", issue)
		}
	}
	return nil
}

func loadKeys(o options) (map[string]string, error) {
	keys := make(map[string]string)
	if strings.TrimSpace(plugin.OfficialIndexPubkey) != "" {
		keys[plugin.OfficialIndexKeyID] = strings.TrimSpace(plugin.OfficialIndexPubkey)
	}
	add := func(line string) error {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			return nil
		}
		id, pub, ok := strings.Cut(line, "=")
		if !ok {
			return fmt.Errorf("公钥行格式应为 key_id=BASE64：%s", line)
		}
		id, pub = strings.TrimSpace(id), strings.TrimSpace(pub)
		if id == "" || pub == "" {
			return fmt.Errorf("公钥行 key_id/值不能为空")
		}
		raw, err := base64.StdEncoding.DecodeString(pub)
		if err != nil || len(raw) != 32 {
			return fmt.Errorf("公钥 %s 必须是 base64 的 32 字节 Ed25519 公钥", id)
		}
		keys[id] = pub
		return nil
	}
	if o.keysFile != "" {
		data, err := os.ReadFile(o.keysFile)
		if err != nil {
			return nil, fmt.Errorf("读取公钥文件失败：%w", err)
		}
		for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			if err := add(line); err != nil {
				return nil, err
			}
		}
	}
	for _, spec := range o.keys {
		if err := add(spec); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

func resolvePackage(download, indexDir, packagesDir string) (string, error) {
	raw := strings.TrimSpace(download)
	if raw == "" {
		return "", fmt.Errorf("下载地址为空")
	}
	u, err := url.Parse(raw)
	if err == nil && u.Scheme != "" {
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			base := filepath.Base(u.Path)
			if base == "." || base == "/" || base == "" {
				return "", fmt.Errorf("下载地址没有文件名：%s", raw)
			}
			return filepath.Join(packagesDir, base), nil
		case "file":
			p := u.Path
			if runtime.GOOS == "windows" && strings.HasPrefix(p, "/") {
				p = p[1:]
			}
			return filepath.FromSlash(p), nil
		default:
			return "", fmt.Errorf("不支持的下载地址：%s", raw)
		}
	}
	if filepath.IsAbs(raw) {
		return raw, nil
	}
	local := filepath.Join(indexDir, filepath.FromSlash(raw))
	if _, err := os.Stat(local); err == nil {
		return local, nil
	}
	return filepath.Join(packagesDir, filepath.Base(filepath.FromSlash(raw))), nil
}

func sameStringSet(a, b []string) bool {
	as := append([]string(nil), a...)
	bs := append([]string(nil), b...)
	sort.Strings(as)
	sort.Strings(bs)
	return strings.Join(as, "\x00") == strings.Join(bs, "\x00")
}

func formatDeps(deps []plugin.Dependency) []string {
	out := make([]string, 0, len(deps))
	for _, d := range deps {
		out = append(out, d.ID+" "+d.Version)
	}
	sort.Strings(out)
	return out
}

func sameDependencies(a, b []plugin.Dependency) bool {
	return sameStringSet(formatDeps(a), formatDeps(b))
}

func shortHash(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
