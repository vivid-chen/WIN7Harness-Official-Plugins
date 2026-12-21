package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectDocBlock(t *testing.T) {
	root := t.TempDir()
	os.Setenv("WIN7HARNESS_HOME", filepath.Join(root, "home"))
	sub := filepath.Join(root, "proj", "src")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(root, "proj", "AGENTS.md"), []byte("# 约定\n必须用 tabs，禁止引入三方依赖。"), 0o644)

	block := ProjectDocBlock(sub)
	if !contains(block, "禁止引入三方依赖") || !contains(block, "AGENTS.md") {
		t.Fatalf("项目约定未注入: %q", block)
	}
	// 改文件后缓存必须失效，不能继续注入旧约定。
	os.WriteFile(filepath.Join(root, "proj", "AGENTS.md"), []byte("# 约定\n必须用 spaces，禁止引入内部包。"), 0o644)
	block = ProjectDocBlock(sub)
	if !contains(block, "禁止引入内部包") || contains(block, "禁止引入三方依赖") {
		t.Fatalf("项目约定缓存未失效: %q", block)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
