package core

import "strings"

// ModelCapabilities 是依据模型名/端点/元数据推测的保守能力提示。
type ModelCapabilities struct {
	ContextWindow int    `json:"context_window,omitempty"`
	MaxOutput     int    `json:"max_output,omitempty"`
	Source        string `json:"source,omitempty"`
}

const (
	DefaultAutoContextWindow = 128_000
	DefaultAutoMaxOutput     = 8192
	DefaultSmallMaxOutput    = 4096
	// DefaultAutoMaxOutputCap 自动模式下单次回复长度的默认软顶：
	// 部分端点在 /models 中会声明超大 max_output（如 393,216），直接全量请求易导致单轮耗时过长或费用失控；
	// 需要超长输出时用户仍可在设置里手动选择 65,536。
	DefaultAutoMaxOutputCap = 32_768
)

// SuggestModelCapabilities 按常见模型名给出保守建议。
// 返回 0 表示没有可靠线索，调用方应继续用手动窗口或 128k 兜底。
func SuggestModelCapabilities(baseURL, model string) ModelCapabilities {
	lowModel := strings.ToLower(strings.TrimSpace(model))
	lowBase := strings.ToLower(strings.TrimSpace(baseURL))
	if lowModel == "" {
		return ModelCapabilities{}
	}
	switch {
	case strings.Contains(lowModel, "gemini"):
		return ModelCapabilities{ContextWindow: 1_000_000, MaxOutput: 8192, Source: "Gemini 系列常见 1M"}
	case strings.Contains(lowModel, "claude"):
		return ModelCapabilities{ContextWindow: 200_000, MaxOutput: 8192, Source: "Claude 系列常见 200k"}
	case strings.Contains(lowModel, "kimi") || strings.Contains(lowModel, "moonshot"):
		return ModelCapabilities{ContextWindow: 256_000, MaxOutput: 8192, Source: "Kimi/Moonshot 常见 256k"}
	case strings.Contains(lowModel, "qwen") || strings.Contains(lowModel, "qwq"):
		return ModelCapabilities{ContextWindow: 131_072, MaxOutput: 8192, Source: "Qwen 系列常见 128k"}
	case strings.Contains(lowModel, "deepseek"):
		return ModelCapabilities{ContextWindow: 128_000, MaxOutput: 8192, Source: "DeepSeek 系列常见 128k"}
	case strings.Contains(lowModel, "glm"):
		return ModelCapabilities{ContextWindow: 128_000, MaxOutput: 8192, Source: "GLM 系列常见 128k"}
	case strings.Contains(lowModel, "minimax"):
		return ModelCapabilities{ContextWindow: 1_000_000, MaxOutput: 8192, Source: "MiniMax 系列常见 1M"}
	case strings.Contains(lowModel, "gpt-4.1") || strings.Contains(lowModel, "gpt-5"):
		return ModelCapabilities{ContextWindow: 1_000_000, MaxOutput: 16384, Source: "GPT-4.1/5 系列常见 1M"}
	case strings.Contains(lowModel, "gpt-4o") || strings.Contains(lowModel, "gpt-4"):
		return ModelCapabilities{ContextWindow: 128_000, MaxOutput: 8192, Source: "GPT-4 系列常见 128k"}
	case isOpenAIReasoningModel(lowModel):
		return ModelCapabilities{ContextWindow: 200_000, MaxOutput: 16384, Source: "OpenAI o 系列常见 200k"}
	case strings.Contains(lowBase, "11434") || strings.Contains(lowBase, "1234") || strings.Contains(lowModel, "ollama"):
		return ModelCapabilities{ContextWindow: 32_768, MaxOutput: 4096, Source: "本地模型保守按 32k"}
	}
	return ModelCapabilities{}
}

func isOpenAIReasoningModel(lowModel string) bool {
	if _, after, ok := strings.Cut(lowModel, "/"); ok {
		lowModel = after
	}
	for _, prefix := range []string{"o1", "o3", "o4"} {
		if lowModel == prefix || strings.HasPrefix(lowModel, prefix+"-") {
			return true
		}
	}
	return false
}

func lookupModelCaps(p Provider, model string) (ModelCapabilities, bool) {
	if len(p.ModelCaps) == 0 || model == "" {
		return ModelCapabilities{}, false
	}
	if meta, ok := p.ModelCaps[model]; ok {
		return meta, true
	}
	low := strings.ToLower(model)
	for k, meta := range p.ModelCaps {
		nk := NormalizeModelID(p.BaseURL, strings.TrimSpace(k))
		if nk == model || strings.ToLower(nk) == low || strings.ToLower(strings.TrimSpace(k)) == low {
			return meta, true
		}
	}
	return ModelCapabilities{}, false
}

// ResolveModelCapabilities 按「/models 缓存元数据 -> 模型系列启发式 -> 128k 保守兜底」
// 解析当前模型的默认上下文窗口与单次输出上限。
func ResolveModelCapabilities(p Provider, model string) ModelCapabilities {
	model = NormalizeModelID(p.BaseURL, strings.TrimSpace(model))
	if model == "" {
		model = NormalizeModelID(p.BaseURL, strings.TrimSpace(p.Model))
	}

	var ctx, maxOut int
	var source string
	if meta, ok := lookupModelCaps(p, model); ok {
		if meta.ContextWindow > 0 {
			ctx = meta.ContextWindow
		}
		if meta.MaxOutput > 0 {
			maxOut = meta.MaxOutput
		}
		if ctx > 0 || maxOut > 0 {
			source = strings.TrimSpace(meta.Source)
			if source == "" {
				source = "端点 /models 元数据"
			}
		}
	}

	sugg := SuggestModelCapabilities(p.BaseURL, model)
	if ctx <= 0 && sugg.ContextWindow > 0 {
		ctx = sugg.ContextWindow
		if source == "" {
			source = sugg.Source
		}
	}
	if maxOut <= 0 && sugg.MaxOutput > 0 {
		maxOut = sugg.MaxOutput
	}

	if ctx <= 0 {
		ctx = DefaultAutoContextWindow
		if source == "" {
			source = "默认兜底 128k"
		}
	}
	if maxOut <= 0 {
		if ctx < 64_000 {
			maxOut = DefaultSmallMaxOutput
		} else {
			maxOut = DefaultAutoMaxOutput
		}
	}

	capOut := ctx / 3
	if capOut < 512 {
		capOut = 512
	}
	if capOut > DefaultAutoMaxOutputCap {
		capOut = DefaultAutoMaxOutputCap
	}
	if maxOut > capOut {
		maxOut = capOut
	}
	return ModelCapabilities{
		ContextWindow: ctx,
		MaxOutput:     maxOut,
		Source:        source,
	}
}

// ResolveContextParams 解析最终生效的记忆窗口与单次回复长度：用户显式设置优先，0 则按模型自动决定。
func ResolveContextParams(cfg *Config, p Provider, model string) (ctxWindow int, maxTokens int, caps ModelCapabilities) {
	caps = ResolveModelCapabilities(p, model)
	ctxWindow = caps.ContextWindow
	if cfg != nil && cfg.ContextWindow > 0 {
		ctxWindow = cfg.ContextWindow
	}
	maxTokens = caps.MaxOutput
	if cfg != nil && cfg.MaxTokens > 0 {
		maxTokens = cfg.MaxTokens
	}
	return ctxWindow, maxTokens, caps
}
