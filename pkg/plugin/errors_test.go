package plugin

import (
	"errors"
	"strings"
	"testing"

	"win7harness/internal/core"
)

func TestErrorStageAndIs(t *testing.T) {
	err := NewError(StageVerify, "demo-plugin", "1.0.0", "signature", errors.New("bad sig"))
	if StageOf(err) != StageVerify {
		t.Fatalf("stage=%q", StageOf(err))
	}
	if !errors.Is(err, &Error{Stage: StageVerify}) {
		t.Fatal("errors.Is 应按阶段匹配")
	}
	if errors.Is(err, &Error{Stage: StageDeps}) {
		t.Fatal("不同阶段不应匹配")
	}
	var pe *Error
	if !errors.As(err, &pe) || pe.PluginID != "demo-plugin" || pe.Version != "1.0.0" {
		t.Fatalf("pe=%+v", pe)
	}
	if !strings.Contains(err.Error(), "插件包校验失败") || !strings.Contains(err.Error(), "demo-plugin") {
		t.Fatalf("message=%q", err.Error())
	}
}

func TestRedactTextURLAndSecrets(t *testing.T) {
	in := "download https://example.com/index.json?token=abc&key=def&foo=bar failed; secret=xyz"
	out := RedactText(in)
	if strings.Contains(out, "abc") || strings.Contains(out, "def") || strings.Contains(out, "xyz") {
		t.Fatalf("sensitive value leaked: %q", out)
	}
	if !strings.Contains(out, "foo=bar") || !strings.Contains(out, "***") {
		t.Fatalf("unexpected redaction: %q", out)
	}
}

func TestTail(t *testing.T) {
	out := Tail(strings.Repeat("a", 3000), 2048)
	if len([]rune(out)) != 2049 || !strings.HasPrefix(out, "…") {
		t.Fatalf("tail len=%d head=%q", len([]rune(out)), out[:min(3, len(out))])
	}
}

func TestRecoverStage(t *testing.T) {
	var err error
	func() {
		defer Recover(StageInstall, "demo-plugin", "1.0.0", "install", &err)
		panic("boom")
	}()
	if StageOf(err) != StageInstall || !strings.Contains(err.Error(), "panic") {
		t.Fatalf("err=%v", err)
	}
}

func TestInstallErrorStages(t *testing.T) {
	t.Run("signature", func(t *testing.T) {
		cfg := newTestConfig(t)
		_, err := InstallLocalWithOptions(validZip(t), InstallOptions{RequireSignature: true}, cfg,
			func(*core.Config) error { return nil })
		if StageOf(err) != StageVerify {
			t.Fatalf("err=%v stage=%q", err, StageOf(err))
		}
	})
	t.Run("dependency", func(t *testing.T) {
		cfg := newTestConfig(t)
		zipPath := writeTestZip(t, []zipEntry{{
			name: ManifestFile,
			body: string(testManifestJSON("a-plugin", "1.0.0", []Dependency{{ID: "missing-plugin", Version: "*"}})),
		}})
		_, err := InstallLocal(zipPath, cfg, func(*core.Config) error { return nil })
		if StageOf(err) != StageDeps {
			t.Fatalf("err=%v stage=%q", err, StageOf(err))
		}
	})
	t.Run("runtime", func(t *testing.T) {
		cfg := newTestConfig(t)
		zipPath := writeTestZip(t, []zipEntry{{
			name: ManifestFile,
			body: string(runtimeManifestJSON(t, "a-plugin", "1.0.0", []RuntimeRequirement{{Command: "missing-runtime-xyz"}})),
		}})
		_, err := InstallLocal(zipPath, cfg, func(*core.Config) error { return nil })
		if StageOf(err) != StageRuntime {
			t.Fatalf("err=%v stage=%q", err, StageOf(err))
		}
	})
	t.Run("extract", func(t *testing.T) {
		cfg := newTestConfig(t)
		zipPath := writeTestZip(t, []zipEntry{
			{name: ManifestFile, body: validManifestJSON()},
			{name: "../evil.txt", body: "bad"},
		})
		_, err := InstallLocal(zipPath, cfg, func(*core.Config) error { return nil })
		if StageOf(err) != StageExtract {
			t.Fatalf("err=%v stage=%q", err, StageOf(err))
		}
	})
	t.Run("config", func(t *testing.T) {
		cfg := newTestConfig(t)
		_, err := InstallLocalWithOptions(validZip(t), InstallOptions{}, cfg,
			func(*core.Config) error { return errors.New("save failed") })
		if StageOf(err) != StageConfig {
			t.Fatalf("err=%v stage=%q", err, StageOf(err))
		}
		if len(cfg.Plugins) != 0 {
			t.Fatalf("cfg=%+v", cfg.Plugins)
		}
	})
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
