package core

import (
	"strings"
	"testing"
)

func TestMaskURLSecrets(t *testing.T) {
	in := "https://user:pass@gateway.example/v1?api_key=sk-secret&model=x&token=abc"
	got := maskURLSecrets(in)
	for _, leak := range []string{"pass", "sk-secret", "abc"} {
		if strings.Contains(got, leak) {
			t.Fatalf("URL 脱敏遗漏 %q：%s", leak, got)
		}
	}
	if !strings.Contains(got, "gateway.example") || !strings.Contains(got, "model=x") {
		t.Fatalf("非敏感部分不应被破坏：%s", got)
	}
}

func TestRedactMCPCommand(t *testing.T) {
	got := redactArgs([]string{"server --api-key=sk-secret TOKEN=abc"})
	if strings.Contains(got[0], "sk-secret") || strings.Contains(got[0], "abc") {
		t.Fatalf("MCP 命令行脱敏失败：%s", got[0])
	}
}

func TestRedactArgsMasksSpaceSeparatedSecret(t *testing.T) {
	got := redactArgs([]string{"--api-key", "sk-live-123", "--verbose"})
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "sk-live-123") {
		t.Fatalf("空格分隔的密钥泄漏：%v", got)
	}
	if got[0] != "--api-key" || got[2] != "--verbose" {
		t.Fatalf("非敏感参数不应被破坏：%v", got)
	}
}

func TestRedactArgsMasksHeaderValue(t *testing.T) {
	got := redactArgs([]string{"-H", "Authorization: Bearer abc123"})
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "abc123") {
		t.Fatalf("Header 密钥泄漏：%v", got)
	}
}

func TestMCPServerRedactedMasksMalformedHeader(t *testing.T) {
	m := MCPServer{Headers: []string{"Authorization Bearer abc123", "X-Trace: keep"}}
	got := strings.Join(m.Redacted(), "\n")
	if strings.Contains(got, "abc123") {
		t.Fatalf("畸形 Header 泄漏凭据：%s", got)
	}
	if !strings.Contains(got, "X-Trace: keep") {
		t.Fatalf("普通 Header 不应被破坏：%s", got)
	}
}
