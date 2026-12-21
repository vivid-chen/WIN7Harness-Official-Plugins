package plugin

import (
	"fmt"
	"strings"
	"testing"

	"win7harness/internal/core"
)

func manifestWith(version string, perms []string) string {
	quoted := make([]string, len(perms))
	for i, p := range perms {
		quoted[i] = fmt.Sprintf("%q", p)
	}
	return fmt.Sprintf(`{
  "schema_version": 1, "id": "demo-plugin", "name": "Demo Plugin", "version": %q,
  "description": "demo", "author": "tester", "api_version": 1, "min_app_version": "1.0.0",
  "permissions": [%s],
  "mcp": {"command": "node", "args": ["server.js"]}
}`, version, strings.Join(quoted, ","))
}

func hasPerm(list []string, want string) bool {
	for _, p := range list {
		if p == want {
			return true
		}
	}
	return false
}

func TestUpgradeRequiresPermissionExpansionConsent(t *testing.T) {
	cfg, _ := installDemo(t)
	save := func(*core.Config) error { return nil }
	v2 := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: manifestWith("1.3.0", []string{"process.exec", "fs.read", "net.http"})},
		{name: "server.js", body: "console.log('v2')"},
	})

	if _, err := UpgradeLocalWithOptions(v2, InstallOptions{}, cfg, save); err == nil || !strings.Contains(err.Error(), "新权限") {
		t.Fatalf("权限扩张应被拒绝，实际 %v", err)
	}
	if cfg.Plugins[0].Version != "1.2.3" {
		t.Fatalf("拒绝后配置不应变化：%+v", cfg.Plugins[0])
	}

	if _, err := UpgradeLocalWithOptions(v2, InstallOptions{AllowPermissionExpansion: true}, cfg, save); err != nil {
		t.Fatalf("确认后升级应成功：%v", err)
	}
	if cfg.Plugins[0].Version != "1.3.0" || !hasPerm(cfg.Plugins[0].ConsentedPermissions, "net.http") {
		t.Fatalf("升级后快照未更新：%+v", cfg.Plugins[0])
	}

	if _, err := Rollback(cfg, "demo-plugin", save); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if hasPerm(cfg.Plugins[0].ConsentedPermissions, "net.http") {
		t.Fatalf("回滚后快照应回到上一版权限：%+v", cfg.Plugins[0])
	}
}

func TestSetEnabledRecordsConsentSnapshot(t *testing.T) {
	cfg, _ := installDemo(t)
	cfg.Plugins[0].ConsentedPermissions = nil
	if err := SetEnabled(cfg, "demo-plugin", true, func(*core.Config) error { return nil }); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if !hasPerm(cfg.Plugins[0].ConsentedPermissions, "fs.read") {
		t.Fatalf("启用后应记录权限快照：%+v", cfg.Plugins[0])
	}
}

func TestPermissionDiff(t *testing.T) {
	got := PermissionDiff([]string{"fs.read", "process.exec"}, []string{"fs.READ", "net.http", "fs.write", "net.http"})
	if strings.Join(got, ",") != "net.http,fs.write" {
		t.Fatalf("diff=%v", got)
	}
	if len(PermissionDiff(nil, nil)) != 0 {
		t.Fatal("空集合不应产生差异")
	}
}
