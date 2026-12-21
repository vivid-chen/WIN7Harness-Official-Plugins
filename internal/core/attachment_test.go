package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveAttachmentFileSanitizesAndDedup(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	raw := []byte("hello attachment")
	p1, err := SaveAttachmentFile("conv1", `..\..\evil:name?.txt`, raw)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := SaveAttachmentFile("conv1", `..\..\evil:name?.txt`, raw)
	if err != nil {
		t.Fatal(err)
	}
	if p1 != p2 {
		t.Fatalf("相同内容应命中同一附件: %s / %s", p1, p2)
	}
	if got := AttachmentDisplayName(p1); got == "" || strings.ContainsAny(got, `<>:"/\|?*`) {
		t.Fatalf("显示名不合法: %q", got)
	}
	b, err := os.ReadFile(p1)
	if err != nil || string(b) != string(raw) {
		t.Fatalf("附件内容不对: %q, %v", b, err)
	}
	if filepath.Base(filepath.Dir(p1)) != "conv1" {
		t.Fatalf("附件目录不对: %s", p1)
	}
}

func TestAttachmentDisplayName(t *testing.T) {
	cases := map[string]string{
		"0123456789abcdef-report final.txt": "report final.txt",
		"0123456789abcde-report.txt":        "0123456789abcde-report.txt",
		"plain.txt":                         "plain.txt",
	}
	for in, want := range cases {
		if got := AttachmentDisplayName(in); got != want {
			t.Fatalf("AttachmentDisplayName(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestSanitizeAttachmentName(t *testing.T) {
	cases := map[string]string{
		`..\..\evil.txt`: "evil.txt",
		`a:b?.txt`:       "a_b_.txt",
		"":               "",
		".hidden":        ".hidden",
	}
	for in, want := range cases {
		if got := sanitizeAttachmentName(in); got != want {
			t.Fatalf("sanitizeAttachmentName(%q)=%q, want %q", in, got, want)
		}
	}
}
