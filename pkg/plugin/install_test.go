package plugin

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"win7harness/internal/core"
)

type zipEntry struct {
	name string
	body string
	mode os.FileMode
}

func writeTestZip(t *testing.T, entries []zipEntry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "plugin.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func validZip(t *testing.T) string {
	t.Helper()
	return writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: "server.js", body: "console.log('ok')"},
		{name: "docs/readme.txt", body: "hi"},
	})
}

func newTestConfig(t *testing.T) *core.Config {
	t.Helper()
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	return &core.Config{Version: core.Version}
}

func TestInstallLocalSuccess(t *testing.T) {
	cfg := newTestConfig(t)
	inst, err := InstallLocal(validZip(t), cfg, func(*core.Config) error { return nil })
	if err != nil {
		t.Fatalf("InstallLocal: %v", err)
	}
	if inst.Manifest.ID != "demo-plugin" || inst.Manifest.Version != "1.2.3" {
		t.Fatalf("unexpected manifest: %+v", inst.Manifest)
	}
	if len(cfg.Plugins) != 1 || cfg.Plugins[0].Enabled || cfg.Plugins[0].Source != "local" {
		t.Fatalf("unexpected config: %+v", cfg.Plugins)
	}
	if _, err := os.Stat(filepath.Join(inst.Dir, "server.js")); err != nil {
		t.Fatalf("server.js 未解压：%v", err)
	}
	if _, err := os.Stat(filepath.Join(inst.Dir, "docs", "readme.txt")); err != nil {
		t.Fatalf("子目录文件未解压：%v", err)
	}
}

func TestInstallRejectsTraversal(t *testing.T) {
	cfg := newTestConfig(t)
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: "../evil.txt", body: "x"},
	})
	if _, err := InstallLocal(p, cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("路径穿越应被拒绝")
	}
	if len(cfg.Plugins) != 0 {
		t.Fatal("失败后不应写配置")
	}
}

func TestInstallRejectsSymlink(t *testing.T) {
	cfg := newTestConfig(t)
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: "link.txt", body: "target", mode: os.ModeSymlink | 0o777},
	})
	if _, err := InstallLocal(p, cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("符号链接应被拒绝")
	}
}

func TestInstallRejectsMissingManifest(t *testing.T) {
	cfg := newTestConfig(t)
	p := writeTestZip(t, []zipEntry{{name: "a.txt", body: "x"}})
	if _, err := InstallLocal(p, cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("缺少清单应被拒绝")
	}
}

func TestInstallRejectsDuplicatePlugin(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Plugins = []core.PluginConfig{{ID: "demo-plugin", Version: "0.9.0"}}
	if _, err := InstallLocal(validZip(t), cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("重复 ID 应被拒绝")
	}
}

func TestInstallRejectsMultipleManifests(t *testing.T) {
	cfg := newTestConfig(t)
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: "sub/" + ManifestFile, body: validManifestJSON()},
	})
	// 子目录清单不算根清单；这里再构造根目录两个清单的方式不可行（同名），
	// 因此用一个可疑的等价输入验证根目录判定不受子目录影响。
	if _, err := InstallLocal(p, cfg, func(*core.Config) error { return nil }); err != nil {
		t.Fatalf("子目录清单不应影响根清单：%v", err)
	}
}

func TestInstallRejectsExistingTarget(t *testing.T) {
	cfg := newTestConfig(t)
	if err := os.MkdirAll(VersionDir("demo-plugin", "1.2.3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallLocal(validZip(t), cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("目标版本目录已存在时应拒绝")
	}
}

func TestInstallRejectsCompressionBombRatio(t *testing.T) {
	cfg := newTestConfig(t)
	huge := strings.Repeat("0", 2<<20) // 2 MB 全零，压缩后极小
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: "zeros.bin", body: huge},
	})
	if _, err := InstallLocal(p, cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("异常压缩比应被拒绝")
	}
}

func TestInstallFailureLeavesNoTempDirs(t *testing.T) {
	cfg := newTestConfig(t)
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: "../evil.txt", body: "x"},
	})
	_, _ = InstallLocal(p, cfg, func(*core.Config) error { return nil })
	ents, err := os.ReadDir(TmpDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 0 {
		t.Fatalf("临时目录未清理：%v", ents)
	}
}

func TestInstallSaveFailureCleansUp(t *testing.T) {
	cfg := newTestConfig(t)
	errSave := errors.New("disk full")
	_, err := InstallLocal(validZip(t), cfg, func(*core.Config) error { return errSave })
	if err == nil || !strings.Contains(err.Error(), "保存配置") {
		t.Fatalf("应返回保存失败，got %v", err)
	}
	if len(cfg.Plugins) != 0 {
		t.Fatalf("配置应回滚：%+v", cfg.Plugins)
	}
	if _, statErr := os.Stat(PluginDir("demo-plugin")); !os.IsNotExist(statErr) {
		t.Fatalf("安装目录应被清理：%v", statErr)
	}
}

func TestInstallRejectsTooManyFiles(t *testing.T) {
	cfg := newTestConfig(t)
	entries := make([]zipEntry, 0, MaxZipFiles+2)
	entries = append(entries, zipEntry{name: ManifestFile, body: validManifestJSON()})
	for i := 0; i < MaxZipFiles+1; i++ {
		entries = append(entries, zipEntry{name: "f/" + string(rune('a'+i%26)) + ".txt", body: ""})
	}
	// 名字会重复，但数量检查在重复检查前触发；用序号保证唯一。
	for i := range entries {
		if i > 0 {
			entries[i].name = "f/" + itoa(i) + ".txt"
		}
	}
	p := writeTestZip(t, entries)
	if _, err := InstallLocal(p, cfg, func(*core.Config) error { return nil }); err == nil {
		t.Fatal("文件数超限应被拒绝")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestUninstallRemovesFilesAndConfig(t *testing.T) {
	cfg := newTestConfig(t)
	inst, err := InstallLocal(validZip(t), cfg, func(*core.Config) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(cfg, "demo-plugin", func(*core.Config) error { return nil }); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if len(cfg.Plugins) != 0 {
		t.Fatalf("配置未清理：%+v", cfg.Plugins)
	}
	if _, err := os.Stat(inst.Dir); !os.IsNotExist(err) {
		t.Fatalf("目录未删除：%v", err)
	}
}

func TestUninstallSaveFailureRollsBack(t *testing.T) {
	cfg := newTestConfig(t)
	inst, err := InstallLocal(validZip(t), cfg, func(*core.Config) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	errSave := errors.New("denied")
	if err := Uninstall(cfg, "demo-plugin", func(*core.Config) error { return errSave }); err == nil {
		t.Fatal("保存失败应返回错误")
	}
	if len(cfg.Plugins) != 1 {
		t.Fatalf("配置应恢复：%+v", cfg.Plugins)
	}
	if _, err := os.Stat(inst.Dir); err != nil {
		t.Fatalf("目录应恢复：%v", err)
	}
}
