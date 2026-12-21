package core

import (
	"path/filepath"
	"testing"
)

func TestBaselinePathForIsPerWorkspace(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	a := BaselinePathFor(t.TempDir())
	b := BaselinePathFor(t.TempDir())
	if a == b {
		t.Fatalf("不同工作区不应共用性能基线：%s", a)
	}
	if filepath.Dir(a) != filepath.Dir(b) {
		t.Fatalf("基线应落在同一数据目录：%s vs %s", a, b)
	}
	if got := BaselinePathFor(""); got != BaselinePath() {
		t.Fatalf("空工作区应回退全局基线，实际 %s", got)
	}
}
