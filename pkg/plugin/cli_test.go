package plugin

import (
	"bytes"
	"strings"
	"testing"

	"win7harness/internal/core"
)

func TestRunCLILifecycle(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	cfg := core.Load()
	// 原先使用 registry/plugins 下的示例包；插件生态迁出后改用包内自建的测试 ZIP。
	zipPath := validZip(t)

	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := RunCLI(args, cfg, &out, &errOut)
		return code, out.String(), errOut.String()
	}

	if code, out, _ := run("list"); code != 0 || !strings.Contains(out, "没有已安装插件") {
		t.Fatalf("list: code=%d out=%q", code, out)
	}
	if code, _, errOut := run("install", zipPath); code != 0 {
		t.Fatalf("install: code=%d err=%q", code, errOut)
	}
	if rec, ok := Find(cfg, "demo-plugin"); !ok || rec.Version != "1.2.3" {
		t.Fatalf("install record=%+v ok=%v", rec, ok)
	}
	if code, out, _ := run("list"); code != 0 || !strings.Contains(out, "demo-plugin 1.2.3") {
		t.Fatalf("list after install: code=%d out=%q", code, out)
	}
	if code, _, errOut := run("enable", "demo-plugin"); code != 0 {
		t.Fatalf("enable: code=%d err=%q", code, errOut)
	}
	if rec, _ := Find(cfg, "demo-plugin"); !rec.Enabled {
		t.Fatal("plugin should be enabled")
	}
	if code, out, errOut := run("check", "demo-plugin"); code != 0 || !strings.Contains(out, "通过") {
		t.Fatalf("check: code=%d out=%q err=%q", code, out, errOut)
	}
	if code, _, errOut := run("disable", "demo-plugin"); code != 0 {
		t.Fatalf("disable: code=%d err=%q", code, errOut)
	}
	if code, _, errOut := run("uninstall", "demo-plugin"); code != 0 {
		t.Fatalf("uninstall: code=%d err=%q", code, errOut)
	}
	if _, ok := Find(cfg, "demo-plugin"); ok {
		t.Fatal("plugin should be uninstalled")
	}
}
