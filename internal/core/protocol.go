package core

import "strings"

// 模型 API 协议。Provider.Protocol 为空时按默认 chat 处理，保证老配置兼容。
const (
	ProtocolChat      = "chat"
	ProtocolResponses = "responses"
	ProtocolAnthropic = "anthropic"
	ProtocolGemini    = "gemini"
)

// NormalizeProtocol 把配置/界面里的协议别名归一为规范值；未知值回退 chat。
func NormalizeProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "chat", "openai", "openai-chat", "openai_chat", "chat_completions", "chat-completions":
		return ProtocolChat
	case "responses", "response", "openai-responses", "openai_responses", "responses_api":
		return ProtocolResponses
	case "anthropic", "anthropic-messages", "anthropic_messages", "messages", "claude":
		return ProtocolAnthropic
	case "gemini", "google", "google-gemini", "generate_content", "generatecontent":
		return ProtocolGemini
	default:
		return ProtocolChat
	}
}

// ProtocolLabel 返回协议在诊断/日志里的展示名。
func ProtocolLabel(raw string) string {
	switch NormalizeProtocol(raw) {
	case ProtocolResponses:
		return "OpenAI Responses API"
	case ProtocolAnthropic:
		return "Anthropic Messages"
	case ProtocolGemini:
		return "Google Gemini generateContent"
	default:
		return "OpenAI Chat Completions"
	}
}
