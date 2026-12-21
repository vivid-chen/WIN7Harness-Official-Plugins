package core

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactTextHidesCommonCredentials(t *testing.T) {
	raw := "api_key=sk-abcdef1234567890"
	out := RedactText(raw)
	if strings.Contains(out, "sk-abcdef1234567890") || !strings.Contains(out, "api_key=***") {
		t.Fatalf("key=value 未脱敏：%q", out)
	}

	out = RedactText("Authorization: Bearer abcdefgh12345678")
	if strings.Contains(out, "abcdefgh12345678") {
		t.Fatalf("Bearer 未脱敏：%q", out)
	}

	out = RedactText("https://alice:p@ssw0rd@example.com/v1?api_key=topsecretvalue")
	if strings.Contains(out, "p@ssw0rd") || strings.Contains(out, "topsecretvalue") || !strings.Contains(out, "https://***@example.com") {
		t.Fatalf("URL 凭据未脱敏：%q", out)
	}

	out = RedactText(`{"api_key":"sk-1234567890abcdef","note":"keep"}`)
	if strings.Contains(out, "sk-1234567890abcdef") || !strings.Contains(out, `"note":"keep"`) {
		t.Fatalf("JSON 凭据未脱敏或误删普通字段：%q", out)
	}

	for _, tok := range []string{
		"ghp_1234567890abcdefghij",
		"github_pat_1234567890abcdefghijkl",
		"xoxb-1234567890-abcdef",
		"AKIAABCDEFGHIJKLMNOP",
		"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnop",
	} {
		out = RedactText("value " + tok + " end")
		if strings.Contains(out, tok) {
			t.Fatalf("已知凭据前缀未脱敏 %q：%q", tok, out)
		}
	}

	plain := "hello world 普通日志 tokenizer 说明"
	if got := RedactText(plain); got != plain {
		t.Fatalf("普通文本被误改：%q -> %q", plain, got)
	}
}

func TestLogfRedactsSecretsAndRotatesAtRuntime(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WIN7HARNESS_HOME", dir)
	oldRotate := logAutoRotateBytes
	logAutoRotateBytes = 300
	defer func() { logAutoRotateBytes = oldRotate }()
	InitLog()
	defer CloseLog()

	Logf("调用参数 api_key=sk-verysecret1234567890 token=abc123456789")
	data, err := os.ReadFile(LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sk-verysecret1234567890") || strings.Contains(string(data), "abc123456789") {
		t.Fatalf("日志文件泄露凭据：%s", string(data))
	}
	if !strings.Contains(string(data), "api_key=***") {
		t.Fatalf("日志未保留脱敏占位：%s", string(data))
	}

	// 运行期写入超过阈值应自动轮转，不需要等下次启动。
	for i := 0; i < 12; i++ {
		Logf("填充日志行 %02d %s", i, strings.Repeat("x", 60))
	}
	if _, err := os.Stat(LogPath() + ".1"); err != nil {
		t.Fatalf("运行期未自动轮转：%v", err)
	}
	if LogSize() > 700 {
		t.Fatalf("轮转后新日志仍过大：%d", LogSize())
	}
	tail := LogTail(5)
	joined := strings.Join(tail, "\n")
	if strings.Contains(joined, "sk-verysecret1234567890") {
		t.Fatalf("LogTail 泄露凭据：%s", joined)
	}
}

func TestCrashReportAndDiagRedactSecrets(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("WIN7HARNESS_HOME", dir)
	InitLog()
	Logf("Authorization: Bearer crash-token-1234567890")
	path, err := WriteCrashReport("panic", "detail api_key=sk-crashsecret1234567890")
	CloseLog()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "crash-token-1234567890") || strings.Contains(string(body), "sk-crashsecret1234567890") {
		t.Fatalf("崩溃报告泄露凭据：%s", string(body))
	}

	// 已有的旧崩溃报告/旧日志即使包含明文，导出诊断包时也要再脱敏一次。
	legacyCrash := filepath.Join(CrashDir(), "crash-legacy.txt")
	if err := os.WriteFile(legacyCrash, []byte("old detail password=legacy-pass-123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	opt := DefaultDiagOptions()
	opt.IncludeCrash = true
	zipPath := filepath.Join(dir, "diag-redact.zip")
	if _, err := ExportDiag(zipPath, opt); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	read := func(name string) string {
		for _, f := range zr.File {
			if f.Name != name {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer rc.Close()
			var b strings.Builder
			buf := make([]byte, 4096)
			for {
				n, err := rc.Read(buf)
				if n > 0 {
					b.Write(buf[:n])
				}
				if err != nil {
					break
				}
			}
			return b.String()
		}
		return ""
	}
	if got := read("crash.txt"); strings.Contains(got, "legacy-pass-123456") {
		t.Fatalf("诊断包 crash.txt 未脱敏：%q", got)
	}
	if got := read("logs.txt"); strings.Contains(got, "crash-token-1234567890") {
		t.Fatalf("诊断包 logs.txt 未脱敏：%q", got)
	}
}
