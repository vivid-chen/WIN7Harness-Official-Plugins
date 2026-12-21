package plugin

import (
	"strings"
	"testing"
)

func TestPermissionInfosOrderAndText(t *testing.T) {
	infos := PermissionInfos([]string{"fs.write", "process.exec", "fs.write"})
	if len(infos) != 2 {
		t.Fatalf("infos=%+v", infos)
	}
	if infos[0].Label == "" || infos[0].Desc == "" || infos[0].Code != "fs.write" {
		t.Fatalf("infos=%+v", infos)
	}
	if infos[1].Code != "process.exec" {
		t.Fatalf("顺序应按清单：%+v", infos)
	}
}

func TestPermissionSummaryEmpty(t *testing.T) {
	if got := PermissionSummary(nil); got != "未声明额外权限" {
		t.Fatalf("summary=%q", got)
	}
	if got := PermissionSummary([]string{"process.exec", "fs.read"}); !strings.Contains(got, "可运行本地程序") {
		t.Fatalf("summary=%q", got)
	}
}

func TestRedactedEnv(t *testing.T) {
	env := []string{"DEMO=1", "API_KEY=secret", "token=abc", "PASSWORD=x", "MALFORMED"}
	got := strings.Join(RedactedEnv(env), ",")
	for _, leaked := range []string{"secret", "abc", "PASSWORD=x"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("未脱敏 %q：%s", leaked, got)
		}
	}
	if !strings.Contains(got, "DEMO=1") {
		t.Fatalf("普通变量应保留：%s", got)
	}
}

func TestSandboxWarningMentionsNotSandbox(t *testing.T) {
	if !strings.Contains(SandboxWarning, "不是沙箱") {
		t.Fatal("确认文案必须说明不是沙箱")
	}
}
