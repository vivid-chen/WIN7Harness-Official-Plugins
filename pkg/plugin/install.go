package plugin

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"win7harness/internal/core"
)

const (
	// MaxZipFiles 是单个插件包允许的最大文件数。
	MaxZipFiles = 2000
	// MaxZipFileBytes 是单个文件解压后的最大字节数（64 MB）。
	MaxZipFileBytes int64 = 64 << 20
	// MaxZipTotalBytes 是解压后的总字节数上限（256 MB）。
	MaxZipTotalBytes int64 = 256 << 20
	// MaxZipRatio 是解压/压缩比上限，超过视为压缩炸弹。
	MaxZipRatio = 200
)

// Installed 描述一次成功安装。
type Installed struct {
	Manifest          *Manifest
	Dir               string
	Verified          bool
	PubkeyFingerprint string
}

// InstallOptions 控制安装时的来源校验。
type InstallOptions struct {
	Source string // registry | local
	// ExpectedSHA256 非空时校验整个 ZIP 的哈希。
	ExpectedSHA256 string
	// ExpectedPubkey 非空时要求签名公钥与索引条目一致（base64 原始 32 字节）。
	ExpectedPubkey string
	// RequireSignature 为 true 时没有签名文件直接拒绝。
	RequireSignature bool
	// AllowPublisherChange 允许同 ID 但作者公钥变化的安装（仍需上层显式确认）。
	AllowPublisherChange bool
	// AllowPermissionExpansion 允许升级申请新增权限（上层必须已向用户展示并确认）。
	AllowPermissionExpansion bool
	// IndexURL 是插件来源索引地址；用于记录与跨索引源依赖检查。
	IndexURL string
}

// InstallLocal 安装本地 ZIP：不要求签名；有签名则验证并记录，未签名标记为未验证来源。
func InstallLocal(zipPath string, cfg *core.Config, save func(*core.Config) error) (*Installed, error) {
	return InstallLocalWithOptions(zipPath, InstallOptions{Source: "local"}, cfg, save)
}

// InstallLocalWithOptions 校验并安装一个本地插件 ZIP，同时写入配置记录（默认禁用）。
// save 由调用方提供，通常是 cfg.Save；失败时会删除已解压目录并回滚配置切片。
func InstallLocalWithOptions(zipPath string, opts InstallOptions, cfg *core.Config, save func(*core.Config) error) (inst *Installed, err error) {
	var id, version string
	defer func() {
		if r := recover(); r != nil {
			inst = nil
			err = NewError(StageInstall, id, version, "install", fmt.Errorf("panic: %v", r))
			return
		}
		err = stageOr(err, StageInstall, id, version, "install")
	}()
	if cfg == nil {
		return nil, fmt.Errorf("配置未加载")
	}
	if save == nil {
		return nil, fmt.Errorf("安装失败：缺少配置保存回调")
	}
	zipPath = strings.TrimSpace(zipPath)
	if zipPath == "" {
		return nil, fmt.Errorf("安装失败：未选择插件包")
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("安装失败：无法打开 ZIP：%w", err)
	}
	defer zr.Close()

	manifestData, err := readRootManifest(zr)
	if err != nil {
		return nil, err
	}
	m, err := ParseManifest(manifestData)
	if err != nil {
		return nil, NewError(StageVerify, "", "", "manifest", err)
	}
	id, version = m.ID, m.Version
	if err := VerifyPackageHash(zipPath, opts.ExpectedSHA256); err != nil {
		return nil, NewError(StageVerify, id, version, "package-hash", err)
	}
	verified := false
	fingerprint := ""
	sigData, err := readRootFile(zr, SignatureFile, MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	if len(sigData) > 0 {
		sig, perr := ParseSignature(sigData)
		if perr != nil {
			return nil, NewError(StageVerify, id, version, "signature", fmt.Errorf("签名文件无效：%w", perr))
		}
		_, fp, verr := VerifyManifestSignature(manifestData, sig, opts.ExpectedPubkey)
		if verr != nil {
			return nil, NewError(StageVerify, id, version, "signature", verr)
		}
		verified = true
		fingerprint = fp
	} else if opts.RequireSignature {
		return nil, NewError(StageVerify, id, version, "signature", fmt.Errorf("缺少作者签名（%s）", SignatureFile))
	}
	for _, p := range cfg.Plugins {
		if p.ID == m.ID {
			if fingerprint != "" && p.PubkeyFingerprint != "" &&
				!strings.EqualFold(fingerprint, p.PubkeyFingerprint) && !opts.AllowPublisherChange {
				return nil, NewError(StageInstall, id, version, "publisher",
					fmt.Errorf("发布者变更（原公钥 %s，新公钥 %s），需显式确认", p.PubkeyFingerprint, fingerprint))
			}
			return nil, NewError(StageInstall, id, version, "install",
				fmt.Errorf("插件 %s 已安装（版本 %s）；升级请使用升级流程", m.ID, p.Version))
		}
	}
	if issues := CheckManifestDependenciesFrom(cfg, m, opts.IndexURL); len(issues) > 0 {
		return nil, NewError(StageDeps, id, version, "deps", fmt.Errorf("%s", strings.Join(issues, "；")))
	}
	target := VersionDir(m.ID, m.Version)
	if _, err := os.Stat(target); err == nil {
		return nil, NewError(StageInstall, id, version, "install", fmt.Errorf("目标版本目录已存在：%s", target))
	}
	if err := EnsureDirs(); err != nil {
		return nil, NewError(StageExtract, id, version, "extract", fmt.Errorf("创建插件目录：%w", err))
	}

	tmp, err := os.MkdirTemp(TmpDir(), m.ID+"-")
	if err != nil {
		return nil, NewError(StageExtract, id, version, "extract", fmt.Errorf("创建临时目录：%w", err))
	}
	moved := false
	defer func() {
		if !moved {
			_ = os.RemoveAll(tmp)
		}
	}()

	if err := extractZip(zr, tmp); err != nil {
		return nil, NewError(StageExtract, id, version, "extract", err)
	}
	// 解压后基于真实目录再次校验，确认相对命令/cwd 没有逃逸。
	onDisk, err := os.ReadFile(ManifestPath(tmp))
	if err != nil {
		return nil, NewError(StageExtract, id, version, "extract", fmt.Errorf("解压后缺少清单：%w", err))
	}
	m2, err := ParseManifest(onDisk)
	if err != nil {
		return nil, NewError(StageVerify, id, version, "manifest", fmt.Errorf("解压后清单无效：%w", err))
	}
	if m2.ID != m.ID || m2.Version != m.Version {
		return nil, NewError(StageVerify, id, version, "manifest", fmt.Errorf("解压后的清单与初始解析不一致"))
	}
	if err := m2.Validate(tmp); err != nil {
		return nil, NewError(StageVerify, id, version, "manifest", err)
	}
	if issues := RuntimeIssues(NewRuntimeChecker().Check(m2.Runtime, tmp)); len(issues) > 0 {
		return nil, NewError(StageRuntime, id, version, "runtime", fmt.Errorf("%s", strings.Join(issues, "；")))
	}

	if err := os.MkdirAll(PluginDir(m.ID), 0o755); err != nil {
		return nil, NewError(StageExtract, id, version, "extract", fmt.Errorf("创建插件目录：%w", err))
	}
	if err := os.Rename(tmp, target); err != nil {
		return nil, NewError(StageExtract, id, version, "extract", fmt.Errorf("落盘失败：%w", err))
	}
	moved = true

	source := strings.TrimSpace(opts.Source)
	if source == "" {
		source = "local"
	}
	rec := core.PluginConfig{
		ID: m2.ID, Version: m2.Version, Enabled: false, Source: source,
		IndexURL: strings.TrimSpace(opts.IndexURL),
		Verified: verified, PubkeyFingerprint: fingerprint,
		// 安装预览已展示权限并由用户确认，这里记录快照。
		ConsentedPermissions: append([]string(nil), m2.Permissions...),
	}
	cfg.Plugins = append(cfg.Plugins, rec)
	if err := save(cfg); err != nil {
		cfg.Plugins = cfg.Plugins[:len(cfg.Plugins)-1]
		_ = os.RemoveAll(target)
		// 父目录若已空也删掉，避免留下"插件目录存在但无版本"的残影。
		_ = os.Remove(PluginDir(m2.ID))
		return nil, NewError(StageConfig, id, version, "config", err)
	}
	return &Installed{
		Manifest: m2, Dir: target,
		Verified: verified, PubkeyFingerprint: fingerprint,
	}, nil
}

// readRootManifest 在根目录查找唯一的 harness-plugin.json。
func readRootManifest(zr *zip.ReadCloser) ([]byte, error) {
	data, err := readRootFile(zr, ManifestFile, MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("安装失败：ZIP 根目录缺少 %s", ManifestFile)
	}
	return data, nil
}

// readRootFile 读取根目录下名为 name 的唯一文件；不存在时返回 nil, nil。
func readRootFile(zr *zip.ReadCloser, name string, maxBytes int64) ([]byte, error) {
	var found *zip.File
	for _, f := range zr.File {
		entry := normalizeZipName(f.Name)
		if entry == "" || strings.Contains(entry, "/") || entry != name {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("安装失败：ZIP 根目录存在多个 %s", name)
		}
		found = f
	}
	if found == nil {
		return nil, nil
	}
	if found.UncompressedSize64 > uint64(maxBytes) {
		return nil, fmt.Errorf("安装失败：%s 超过 %d 字节", name, maxBytes)
	}
	rc, err := found.Open()
	if err != nil {
		return nil, fmt.Errorf("安装失败：读取 %s：%w", name, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("安装失败：读取 %s：%w", name, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("安装失败：%s 超过 %d 字节", name, maxBytes)
	}
	return data, nil
}

// validateZipEntries 只读校验 ZIP 条目：数量、路径、重复、符号链接、非常规文件与超限大小。
// 返回常规文件数与解压总量；安装与提交校验共用。
func validateZipEntries(zr *zip.ReadCloser) (files int, total int64, err error) {
	if len(zr.File) > MaxZipFiles {
		return 0, 0, fmt.Errorf("ZIP 文件数 %d 超过上限 %d", len(zr.File), MaxZipFiles)
	}
	var compressed int64
	seen := map[string]bool{}
	for _, f := range zr.File {
		rel, err := safeZipName(f.Name)
		if err != nil {
			return 0, 0, err
		}
		if rel == "" {
			continue
		}
		if seen[rel] {
			return 0, 0, fmt.Errorf("ZIP 存在重复条目：%s", rel)
		}
		seen[rel] = true

		info := f.FileInfo()
		if info.IsDir() {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return 0, 0, fmt.Errorf("ZIP 含符号链接：%s", rel)
		}
		if !info.Mode().IsRegular() {
			return 0, 0, fmt.Errorf("ZIP 含非常规文件：%s", rel)
		}
		if f.UncompressedSize64 > uint64(MaxZipFileBytes) {
			return 0, 0, fmt.Errorf("ZIP 单文件超过 %d MB：%s", MaxZipFileBytes>>20, rel)
		}
		files++
		total += int64(f.UncompressedSize64)
		compressed += int64(f.CompressedSize64)
		if total > MaxZipTotalBytes {
			return 0, 0, fmt.Errorf("ZIP 解压总量超过 %d MB", MaxZipTotalBytes>>20)
		}
	}
	if compressed > 0 && total/compressed > MaxZipRatio {
		return 0, 0, fmt.Errorf("ZIP 压缩比异常（%d:1），已拒绝", total/compressed)
	}
	return files, total, nil
}

// extractZip 解压到 root；条目安全与限额由 validateZipEntries 统一校验。
func extractZip(zr *zip.ReadCloser, root string) error {
	if _, _, err := validateZipEntries(zr); err != nil {
		return err
	}
	for _, f := range zr.File {
		rel, err := safeZipName(f.Name)
		if err != nil {
			return err
		}
		if rel == "" {
			continue
		}
		info := f.FileInfo()
		dest := filepath.Join(root, filepath.FromSlash(rel))
		if info.IsDir() {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return fmt.Errorf("创建目录：%w", err)
			}
			continue
		}
		// validateZipEntries 已校验；写盘前再确认一次目标仍在 root 内。
		if r, relErr := filepath.Rel(root, dest); relErr != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return fmt.Errorf("路径逃逸安装目录：%s", rel)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return fmt.Errorf("创建目录：%w", err)
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("写入文件 %s：%w", rel, err)
		}
		rc, err := f.Open()
		if err != nil {
			out.Close()
			return fmt.Errorf("读取 %s：%w", rel, err)
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, MaxZipFileBytes+1))
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return fmt.Errorf("解压 %s：%w", rel, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("写入 %s：%w", rel, closeErr)
		}
		if n > MaxZipFileBytes {
			return fmt.Errorf("文件超过 %d MB：%s", MaxZipFileBytes>>20, rel)
		}
	}
	return nil
}

func normalizeZipName(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
}

// safeZipName 返回安全的相对路径；目录条目返回空串。
func safeZipName(raw string) (string, error) {
	name := normalizeZipName(raw)
	if name == "" {
		return "", nil
	}
	if strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("ZIP 条目含 NUL：%q", raw)
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") {
		return "", fmt.Errorf("ZIP 含绝对路径：%s", raw)
	}
	if len(name) >= 2 && name[1] == ':' {
		return "", fmt.Errorf("ZIP 含盘符路径：%s", raw)
	}
	clean := path.Clean(name)
	if clean == "." || clean == "/" {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("ZIP 含路径穿越：%s", raw)
	}
	if strings.HasSuffix(name, "/") {
		return "", nil
	}
	return clean, nil
}

// Uninstall 卸载插件：先把目录移到回收目录，保存配置成功后再删除。
func Uninstall(cfg *core.Config, id string, save func(*core.Config) error) error {
	if cfg == nil || save == nil {
		return fmt.Errorf("卸载失败：配置未加载")
	}
	id = strings.TrimSpace(id)
	idx := -1
	for i, p := range cfg.Plugins {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("卸载失败：插件 %s 未安装", id)
	}
	if deps := Dependents(cfg, id); len(deps) > 0 {
		return fmt.Errorf("卸载失败：以下插件依赖 %s：%s；请先处理依赖者", id, strings.Join(deps, "、"))
	}
	if err := EnsureDirs(); err != nil {
		return fmt.Errorf("卸载失败：%w", err)
	}
	src := PluginDir(id)
	trash := filepath.Join(TmpDir(), fmt.Sprintf("uninstall-%s-%d", id, os.Getpid()))
	_ = os.RemoveAll(trash)
	renamed := false
	if _, err := os.Stat(src); err == nil {
		if err := os.Rename(src, trash); err != nil {
			return fmt.Errorf("卸载失败：插件可能正在运行，请先禁用：%w", err)
		}
		renamed = true
	}
	rec := cfg.Plugins[idx]
	cfg.Plugins = append(cfg.Plugins[:idx], cfg.Plugins[idx+1:]...)
	if err := save(cfg); err != nil {
		cfg.Plugins = append(cfg.Plugins, core.PluginConfig{})
		copy(cfg.Plugins[idx+1:], cfg.Plugins[idx:])
		cfg.Plugins[idx] = rec
		if renamed {
			_ = os.Rename(trash, src)
		}
		return fmt.Errorf("卸载失败：保存配置：%w", err)
	}
	if renamed {
		if err := os.RemoveAll(trash); err != nil {
			// 目录已从配置移除，回收失败不阻断卸载，下次启动可清理。
			return nil
		}
	}
	return nil
}
