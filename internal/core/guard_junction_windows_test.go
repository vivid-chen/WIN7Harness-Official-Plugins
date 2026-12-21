//go:build windows

package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// P2：工作区里的 junction 指向外部目录时，词法路径看起来仍在工作区，
// 但真实路径已经越界。EscapesWorkDir 必须在 EvalSymlinks 之后判断。
func TestEscapesWorkDirResolvesJunction(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(work, "jump")
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, outside)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("当前环境不能创建 junction（%v）：%s", err, out)
	}
	defer os.Remove(link)

	if !EscapesWorkDir(work, filepath.Join(link, "evil.txt")) {
		t.Fatal("junction 指向工作区外时 EscapesWorkDir 仍判为工作区内")
	}
	if EscapesWorkDir(work, filepath.Join(work, "normal.txt")) {
		t.Fatal("工作区内普通路径被误判为越界")
	}
}
