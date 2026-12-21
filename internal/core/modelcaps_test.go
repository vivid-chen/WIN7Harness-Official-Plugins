package core

import "testing"

func TestSuggestModelCapabilities(t *testing.T) {
	cases := []struct {
		model string
		want  int
	}{
		{"gemini-2.5-pro", 1_000_000},
		{"claude-sonnet-4", 200_000},
		{"deepseek-flash", 128_000},
		{"qwen3.8-max", 131_072},
		{"unknown-model", 0},
	}
	for _, c := range cases {
		got := SuggestModelCapabilities("", c.model)
		if got.ContextWindow != c.want {
			t.Fatalf("%s 窗口建议 = %d，期望 %d", c.model, got.ContextWindow, c.want)
		}
	}
	local := SuggestModelCapabilities("http://127.0.0.1:11434/v1", "qwen3.8:27b")
	if local.ContextWindow != 131_072 {
		// 模型名优先于端点：qwen 规则先命中，这是有意为之。
		t.Fatalf("qwen 本地建议异常：%+v", local)
	}
}

func TestResolveModelCapabilitiesAndContextParams(t *testing.T) {
	p := Provider{
		BaseURL: "https://api.example.com/v1",
		Model:   "custom-64k",
		ModelCaps: map[string]ModelCapabilities{
			"custom-64k":     {ContextWindow: 65536, MaxOutput: 4096, Source: "端点 /models 元数据"},
			"tiny-8k":        {ContextWindow: 8192, MaxOutput: 8192, Source: "端点 /models 元数据"},
			"deepseek-flash": {ContextWindow: 1_048_576, MaxOutput: 393_216, Source: "端点 /models 元数据"},
		},
	}

	// 1. /models 元数据优先
	caps := ResolveModelCapabilities(p, "custom-64k")
	if caps.ContextWindow != 65536 || caps.MaxOutput != 4096 {
		t.Fatalf("metadata caps = %+v, want 65536/4096", caps)
	}

	// 1b. 超大 max_output 在自动模式下受 32,768 软顶保护
	ds := ResolveModelCapabilities(p, "deepseek-flash")
	if ds.ContextWindow != 1_048_576 || ds.MaxOutput != DefaultAutoMaxOutputCap {
		t.Fatalf("deepseek-flash soft cap = %+v, want 1048576/%d", ds, DefaultAutoMaxOutputCap)
	}

	// 2. 小窗口安全封顶（max_output <= window / 3）
	tiny := ResolveModelCapabilities(p, "tiny-8k")
	if tiny.ContextWindow != 8192 || tiny.MaxOutput != 8192/3 {
		t.Fatalf("tiny clamp = %+v, want 8192/%d", tiny, 8192/3)
	}

	// 3. 无元数据时按模型系列启发式
	claude := ResolveModelCapabilities(p, "claude-3-7-sonnet")
	if claude.ContextWindow != 200_000 || claude.MaxOutput != 8192 {
		t.Fatalf("claude heuristic = %+v, want 200000/8192", claude)
	}
	gpt5 := ResolveModelCapabilities(p, "gpt-5")
	if gpt5.ContextWindow != 1_000_000 || gpt5.MaxOutput != 16384 {
		t.Fatalf("gpt5 heuristic = %+v, want 1000000/16384", gpt5)
	}
	o3 := ResolveModelCapabilities(p, "o3-mini")
	if o3.ContextWindow != 200_000 || o3.MaxOutput != 16384 {
		t.Fatalf("o3 heuristic = %+v, want 200000/16384", o3)
	}

	// 4. 本地未知模型按 32k / 4096
	local := ResolveModelCapabilities(Provider{BaseURL: "http://127.0.0.1:11434/v1"}, "my-local-model")
	if local.ContextWindow != 32_768 || local.MaxOutput != 4096 {
		t.Fatalf("local fallback = %+v, want 32768/4096", local)
	}

	// 5. 未知远端模型兜底 128k / 8192
	unknown := ResolveModelCapabilities(p, "totally-unknown-model")
	if unknown.ContextWindow != 128_000 || unknown.MaxOutput != 8192 {
		t.Fatalf("unknown fallback = %+v, want 128000/8192", unknown)
	}

	// 6. 用户显式设置优先于自动解析
	cfg := DefaultConfig()
	if cfg.MaxTokens != 0 || cfg.ContextWindow != 0 {
		t.Fatalf("DefaultConfig should default MaxTokens=0, ContextWindow=0; got %d/%d", cfg.MaxTokens, cfg.ContextWindow)
	}
	cw, mt, _ := ResolveContextParams(cfg, p, "claude-3-7-sonnet")
	if cw != 200_000 || mt != 8192 {
		t.Fatalf("auto ResolveContextParams = %d/%d, want 200000/8192", cw, mt)
	}
	cfg.ContextWindow = 65536
	cfg.MaxTokens = 4096
	cw, mt, _ = ResolveContextParams(cfg, p, "claude-3-7-sonnet")
	if cw != 65536 || mt != 4096 {
		t.Fatalf("manual ResolveContextParams = %d/%d, want 65536/4096", cw, mt)
	}
	// 手动选 65536 不受自动 32K 软顶限制
	cfg.ContextWindow = 0
	cfg.MaxTokens = 65536
	cw, mt, _ = ResolveContextParams(cfg, p, "deepseek-flash")
	if cw != 1_048_576 || mt != 65536 {
		t.Fatalf("manual 65536 ResolveContextParams = %d/%d, want 1048576/65536", cw, mt)
	}
	cfg.MaxTokens = 0
	cw, mt, _ = ResolveContextParams(cfg, p, "deepseek-flash")
	if cw != 1_048_576 || mt != DefaultAutoMaxOutputCap {
		t.Fatalf("auto deepseek-flash ResolveContextParams = %d/%d, want 1048576/%d", cw, mt, DefaultAutoMaxOutputCap)
	}
}
