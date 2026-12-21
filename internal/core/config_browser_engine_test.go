package core

import (
	"strings"
	"testing"
)

// SPEC-018 AC-6：配置校验三例（chromium109 合法、chromium108 非法、空值默认 auto）。
func TestBrowserEngineValidation(t *testing.T) {
	t.Run("chromium109 合法", func(t *testing.T) {
		cfg := BrowserConfig{Engine: "chromium109"}
		if err := cfg.ValidateEngine(); err != nil {
			t.Fatalf("chromium109 应通过校验，实际 %v", err)
		}
		cfg.Normalize()
		if cfg.Engine != "chromium109" {
			t.Fatalf("Normalize 后 Engine=%q，want chromium109", cfg.Engine)
		}
	})

	t.Run("chromium108 非法并列出合法取值", func(t *testing.T) {
		cfg := BrowserConfig{Engine: "chromium108"}
		err := cfg.ValidateEngine()
		if err == nil {
			t.Fatal("chromium108 应被拒绝")
		}
		msg := err.Error()
		for _, want := range []string{"chromium108", "chromium109", "webview2", "cdp_url"} {
			if !strings.Contains(msg, want) {
				t.Errorf("错误信息缺少 %q：%s", want, msg)
			}
		}
		// 旧行为保持：加载路径的 Normalize 仍静默回落 auto，不阻断启动。
		cfg.Normalize()
		if cfg.Engine != "auto" {
			t.Fatalf("Normalize 后 Engine=%q，want auto", cfg.Engine)
		}
	})

	t.Run("空值默认 auto", func(t *testing.T) {
		cfg := BrowserConfig{}
		if err := cfg.ValidateEngine(); err != nil {
			t.Fatalf("空 engine 应视为合法（等价 auto），实际 %v", err)
		}
		cfg.Normalize()
		if cfg.Engine != "auto" {
			t.Fatalf("Normalize 后 Engine=%q，want auto", cfg.Engine)
		}
	})

	t.Run("大小写与空白归一", func(t *testing.T) {
		cfg := BrowserConfig{Engine: "  Chromium109 "}
		if err := cfg.ValidateEngine(); err != nil {
			t.Fatalf("应大小写/空白不敏感，实际 %v", err)
		}
		cfg.Normalize()
		if cfg.Engine != "chromium109" {
			t.Fatalf("Normalize 后 Engine=%q，want chromium109", cfg.Engine)
		}
	})
}
