package core

import "testing"

func TestNormalizeProtocol(t *testing.T) {
	cases := map[string]string{
		"":                   ProtocolChat,
		"chat":               ProtocolChat,
		"openai":             ProtocolChat,
		"OpenAI-Chat":        ProtocolChat,
		"chat_completions":   ProtocolChat,
		"responses":          ProtocolResponses,
		"openai-responses":   ProtocolResponses,
		"response":           ProtocolResponses,
		"anthropic":          ProtocolAnthropic,
		"Anthropic-Messages": ProtocolAnthropic,
		"claude":             ProtocolAnthropic,
		"messages":           ProtocolAnthropic,
		"gemini":             ProtocolGemini,
		"google":             ProtocolGemini,
		"generateContent":    ProtocolGemini,
		"unknown-proto":      ProtocolChat,
	}
	for in, want := range cases {
		if got := NormalizeProtocol(in); got != want {
			t.Errorf("NormalizeProtocol(%q) = %q, want %q", in, got, want)
		}
	}
	if got := ProtocolLabel(ProtocolAnthropic); got != "Anthropic Messages" {
		t.Errorf("ProtocolLabel anthropic = %q", got)
	}
}
