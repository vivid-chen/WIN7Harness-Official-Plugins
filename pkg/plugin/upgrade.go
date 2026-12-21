package plugin

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"win7harness/internal/core"
)

// UpgradeLocalWithOptions 把同 ID 的插件升级到更高版本。
// 校验包哈希、签名、公钥、依赖与依赖者范围后，保留旧版本目录并写 previous。
func UpgradeLocalWithOptions(zipPath string, opts InstallOptions, cfg *core.Config, save func(*core.Config) error) (inst *Installed, err error) {
	var pluginID, version string
	defer func() {
		if r := recover(); r != nil {
			inst = nil
			err = NewError(StageInstall, pluginID, version, "upgrade", fmt.Errorf("panic: %v", r))
			return
		}
		err = stageOr(err, StageInstall, pluginID, version, "upgrade")
	}()
	if cfg == nil {
		return nil, fmt.Errorf("配置未加载")
	}
	if save == nil {
		return nil, fmt.Errorf("升级失败：缺少配置保存回调")
	}
	zipPath = strings.TrimSpace(zipPath)
	if zipPath == "" {
		return nil, fmt.Errorf("升级失败：未选择插件包")
	}

	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("升级失败：无法打开 ZIP：%w", err)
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
	pluginID, version = m.ID, m.Version
	if err := VerifyPackageHash(zipPath, opts.ExpectedSHA256); err != nil {
		return nil, NewError(StageVerify, pluginID, version, "package-hash", err)
	}
	verified, fingerprint, err := verifyUpgradeSignature(zr, manifestData, opts)
	if err != nil {
		return nil, NewError(StageVerify, pluginID, version, "signature", err)
	}

	idx := -1
	for i, p := range cfg.Plugins {
		if p.ID == m.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, NewError(StageInstall, pluginID, version, "upgrade", fmt.Errorf("插件 %s 未安装", m.ID))
	}
	cur := cfg.Plugins[idx]
	if _, err := ManifestFor(cur); err != nil {
		return nil, NewError(StageInstall, pluginID, version, "upgrade", fmt.Errorf("当前版本不可用：%w", err))
	}
	oldV, err := parseSemver(cur.Version)
	if err != nil {
		return nil, NewError(StageInstall, pluginID, version, "upgrade", fmt.Errorf("当前版本不合法：%w", err))
	}
	newV, err := parseSemver(m.Version)
	if err != nil {
		return nil, NewError(StageInstall, pluginID, version, "upgrade", fmt.Errorf("新版本不合法：%w", err))
	}
	if compareSemver(newV, oldV) <= 0 {
		return nil, NewError(StageInstall, pluginID, version, "upgrade",
			fmt.Errorf("版本未提升（当前 %s，新版本 %s）", cur.Version, m.Version))
	}
	if cur.Verified && !verified {
		return nil, NewError(StageVerify, pluginID, version, "signature", fmt.Errorf("新版本缺少可验证的作者签名，拒绝降级信任"))
	}
	if verified && cur.PubkeyFingerprint != "" && fingerprint != "" &&
		!strings.EqualFold(cur.PubkeyFingerprint, fingerprint) && !opts.AllowPublisherChange {
		return nil, NewError(StageVerify, pluginID, version, "publisher",
			fmt.Errorf("发布者变更（原公钥 %s，新公钥 %s），需显式确认", cur.PubkeyFingerprint, fingerprint))
	}
	if added := PermissionDiff(ConsentedFor(cur), m.Permissions); len(added) > 0 && !opts.AllowPermissionExpansion {
		return nil, NewError(StageVerify, pluginID, version, "permissions",
			fmt.Errorf("新版本申请新权限：%s；请确认后重试", PermissionSummary(added)))
	}
	if issues := CheckManifestDependenciesFrom(cfg, m, opts.IndexURL); len(issues) > 0 {
		return nil, NewError(StageDeps, pluginID, version, "deps", fmt.Errorf("%s", strings.Join(issues, "；")))
	}
	if issues := CheckDependentsForVersion(cfg, m.ID, m.Version); len(issues) > 0 {
		return nil, NewError(StageDeps, pluginID, version, "dependents", fmt.Errorf("依赖者范围不满足：%s", strings.Join(issues, "；")))
	}

	target := VersionDir(m.ID, m.Version)
	if _, err := os.Stat(target); err == nil {
		return nil, NewError(StageInstall, pluginID, version, "upgrade", fmt.Errorf("目标版本目录已存在：%s", target))
	}
	if err := EnsureDirs(); err != nil {
		return nil, NewError(StageExtract, pluginID, version, "extract", fmt.Errorf("创建插件目录：%w", err))
	}
	tmp, err := os.MkdirTemp(TmpDir(), m.ID+"-upgrade-")
	if err != nil {
		return nil, NewError(StageExtract, pluginID, version, "extract", fmt.Errorf("创建临时目录：%w", err))
	}
	moved := false
	defer func() {
		if !moved {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := extractZip(zr, tmp); err != nil {
		return nil, NewError(StageExtract, pluginID, version, "extract", err)
	}
	onDisk, err := os.ReadFile(ManifestPath(tmp))
	if err != nil {
		return nil, NewError(StageExtract, pluginID, version, "extract", fmt.Errorf("解压后缺少清单：%w", err))
	}
	m2, err := ParseManifest(onDisk)
	if err != nil {
		return nil, NewError(StageVerify, pluginID, version, "manifest", fmt.Errorf("解压后清单无效：%w", err))
	}
	if m2.ID != m.ID || m2.Version != m.Version {
		return nil, NewError(StageVerify, pluginID, version, "manifest", fmt.Errorf("解压后的清单与初始解析不一致"))
	}
	if err := m2.Validate(tmp); err != nil {
		return nil, NewError(StageVerify, pluginID, version, "manifest", err)
	}
	if issues := RuntimeIssues(NewRuntimeChecker().Check(m2.Runtime, tmp)); len(issues) > 0 {
		return nil, NewError(StageRuntime, pluginID, version, "runtime", fmt.Errorf("%s", strings.Join(issues, "；")))
	}
	if err := os.MkdirAll(PluginDir(m.ID), 0o755); err != nil {
		return nil, NewError(StageExtract, pluginID, version, "extract", fmt.Errorf("创建插件目录：%w", err))
	}
	if err := os.Rename(tmp, target); err != nil {
		return nil, NewError(StageExtract, pluginID, version, "extract", fmt.Errorf("落盘失败：%w", err))
	}
	moved = true

	newRec := cur
	newRec.Version = m2.Version
	newRec.Previous = cur.Version
	newRec.PreviousVerified = cur.Verified
	newRec.PreviousPubkeyFingerprint = cur.PubkeyFingerprint
	newRec.PreviousIndexURL = cur.IndexURL
	newRec.Verified = verified
	newRec.PubkeyFingerprint = fingerprint
	newRec.ConsentedPermissions = append([]string(nil), m2.Permissions...)
	if source := strings.TrimSpace(opts.Source); source != "" {
		newRec.Source = source
	}
	if indexURL := strings.TrimSpace(opts.IndexURL); indexURL != "" {
		newRec.IndexURL = indexURL
	}
	cfg.Plugins[idx] = newRec
	if err := save(cfg); err != nil {
		cfg.Plugins[idx] = cur
		_ = os.RemoveAll(target)
		return nil, NewError(StageConfig, pluginID, version, "config", err)
	}
	cleanupVersions(m.ID, m2.Version, cur.Version)
	return &Installed{
		Manifest: m2, Dir: target,
		Verified: verified, PubkeyFingerprint: fingerprint,
	}, nil
}

// Rollback 把插件切回 previous 版本，并保留刚回退的版本作为新的 previous。
func Rollback(cfg *core.Config, id string, save func(*core.Config) error) (inst *Installed, err error) {
	var version string
	defer func() {
		if r := recover(); r != nil {
			inst = nil
			err = NewError(StageInstall, id, version, "rollback", fmt.Errorf("panic: %v", r))
			return
		}
		err = stageOr(err, StageInstall, id, version, "rollback")
	}()
	if cfg == nil {
		return nil, fmt.Errorf("配置未加载")
	}
	if save == nil {
		return nil, fmt.Errorf("回滚失败：缺少配置保存回调")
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
		return nil, NewError(StageInstall, id, "", "rollback", fmt.Errorf("插件 %s 未安装", id))
	}
	cur := cfg.Plugins[idx]
	prev := strings.TrimSpace(cur.Previous)
	if prev == "" {
		return nil, NewError(StageInstall, id, cur.Version, "rollback", fmt.Errorf("没有可回滚版本"))
	}
	version = prev
	prevRec := core.PluginConfig{ID: id, Version: prev}
	m, err := ManifestFor(prevRec)
	if err != nil {
		return nil, NewError(StageInstall, id, prev, "rollback", fmt.Errorf("上一版本不可用：%w", err))
	}
	prevVerified, prevFP := cur.PreviousVerified, cur.PreviousPubkeyFingerprint
	if !prevVerified {
		if v, fp := verifyInstalledSignature(id, prev); v {
			prevVerified, prevFP = true, fp
		}
	}
	if cur.Verified && !prevVerified {
		return nil, NewError(StageVerify, id, prev, "rollback", fmt.Errorf("上一版本缺少可验证签名，拒绝降级信任"))
	}
	if issues := CheckManifestDependenciesFrom(cfg, m, cur.PreviousIndexURL); len(issues) > 0 {
		return nil, NewError(StageDeps, id, prev, "deps", fmt.Errorf("%s", strings.Join(issues, "；")))
	}
	if issues := CheckDependentsForVersion(cfg, id, prev); len(issues) > 0 {
		return nil, NewError(StageDeps, id, prev, "dependents", fmt.Errorf("依赖者范围不满足：%s", strings.Join(issues, "；")))
	}

	newRec := cur
	newRec.Version = prev
	newRec.Previous = cur.Version
	newRec.PreviousVerified = cur.Verified
	newRec.PreviousPubkeyFingerprint = cur.PubkeyFingerprint
	newRec.PreviousIndexURL = cur.IndexURL
	newRec.IndexURL = cur.PreviousIndexURL
	newRec.Verified = prevVerified
	newRec.PubkeyFingerprint = prevFP
	// 回滚后的权限集合就是上一版清单声明的权限。
	newRec.ConsentedPermissions = append([]string(nil), m.Permissions...)
	cfg.Plugins[idx] = newRec
	if err := save(cfg); err != nil {
		cfg.Plugins[idx] = cur
		return nil, NewError(StageConfig, id, prev, "config", err)
	}
	cleanupVersions(id, prev, cur.Version)
	return &Installed{
		Manifest: m, Dir: VersionDir(id, prev),
		Verified: prevVerified, PubkeyFingerprint: prevFP,
	}, nil
}

func verifyUpgradeSignature(zr *zip.ReadCloser, manifestData []byte, opts InstallOptions) (bool, string, error) {
	sigData, err := readRootFile(zr, SignatureFile, MaxManifestBytes)
	if err != nil {
		return false, "", err
	}
	if len(sigData) == 0 {
		if opts.RequireSignature {
			return false, "", fmt.Errorf("缺少作者签名（%s）", SignatureFile)
		}
		return false, "", nil
	}
	sig, err := ParseSignature(sigData)
	if err != nil {
		return false, "", fmt.Errorf("签名文件无效：%w", err)
	}
	_, fp, err := VerifyManifestSignature(manifestData, sig, opts.ExpectedPubkey)
	if err != nil {
		return false, "", err
	}
	return true, fp, nil
}

// verifyInstalledSignature 在配置缺少上一版信任信息时，从磁盘重新验签。
func verifyInstalledSignature(id, version string) (bool, string) {
	dir := VersionDir(id, version)
	manifestData, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return false, ""
	}
	sigData, err := os.ReadFile(filepath.Join(dir, SignatureFile))
	if err != nil || len(sigData) == 0 {
		return false, ""
	}
	sig, err := ParseSignature(sigData)
	if err != nil {
		return false, ""
	}
	_, fp, err := VerifyManifestSignature(manifestData, sig, "")
	if err != nil {
		return false, ""
	}
	return true, fp
}

// cleanupVersions 只保留指定版本目录；删除失败记录日志，不回滚已成功的升级。
func cleanupVersions(id string, keep ...string) {
	entries, err := os.ReadDir(PluginDir(id))
	if err != nil {
		return
	}
	keepSet := make(map[string]bool, len(keep))
	for _, v := range keep {
		if v != "" {
			keepSet[v] = true
		}
	}
	for _, e := range entries {
		if !e.IsDir() || keepSet[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(PluginDir(id), e.Name())); err != nil {
			core.Logf("plugin: 清理旧版本 %s/%s 失败：%v", id, e.Name(), err)
		}
	}
}
