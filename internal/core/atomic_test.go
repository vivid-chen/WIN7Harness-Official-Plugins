package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 原子写：正常覆盖、以及原文件在写失败时不被破坏。
func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("旧内容"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("新内容"), 0o644); err != nil {
		t.Fatalf("原子写失败: %v", err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "新内容" {
		t.Fatalf("内容不对: %q", got)
	}
	// 临时文件不能残留
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".~w7h-") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

func TestWriteFileAtomicToMissingDir(t *testing.T) {
	if err := WriteFileAtomic(filepath.Join(t.TempDir(), "no", "such", "a.txt"), []byte("x"), 0o644); err == nil {
		t.Fatal("目录不存在时应报错")
	}
}
