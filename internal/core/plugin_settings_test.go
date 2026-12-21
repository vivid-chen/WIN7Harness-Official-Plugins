package core

import (
	"os"
	"strings"
	"testing"
)

func TestPluginSettingsEncryptedRoundTrip(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	cfg := Load()
	cfg.Plugins = []PluginConfig{{ID: "asr-cloud", Version: "0.1.0", Enabled: true}}
	if err := SetPluginSettings(cfg, "asr-cloud", map[string]string{
		"base_url": "https://api.example.com/v1",
		"api_key":  "sk-secret",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range []string{"sk-secret", "https://api.example.com/v1"} {
		if strings.Contains(string(raw), plain) {
			t.Fatalf("配置文件里出现明文 %q", plain)
		}
	}
	if !strings.Contains(string(raw), "settings_enc") {
		t.Fatalf("配置缺少 settings_enc：%s", raw)
	}

	loaded := Load()
	if len(loaded.Plugins) != 1 {
		t.Fatalf("plugins=%+v", loaded.Plugins)
	}
	if v, ok := PluginSetting(loaded.Plugins[0], "api_key"); !ok || v != "sk-secret" {
		t.Fatalf("api_key=%q ok=%v", v, ok)
	}
	if got := PluginSettings(loaded.Plugins[0]); len(got) != 2 || got["base_url"] != "https://api.example.com/v1" {
		t.Fatalf("settings=%+v", got)
	}

	// 空值表示删除。
	if err := SetPluginSettings(loaded, "asr-cloud", map[string]string{"api_key": ""}); err != nil {
		t.Fatal(err)
	}
	if _, ok := PluginSetting(loaded.Plugins[0], "api_key"); ok {
		t.Fatal("空值应删除设置")
	}
}

func TestPluginSettingsLimits(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	cfg := Load()
	cfg.Plugins = []PluginConfig{{ID: "p1"}}
	if err := SetPluginSettings(cfg, "nope", map[string]string{"a": "b"}); err == nil {
		t.Fatal("未知插件应报错")
	}
	if err := SetPluginSettings(cfg, "p1", map[string]string{"bad key": "b"}); err == nil {
		t.Fatal("非法键应报错")
	}
	if err := SetPluginSettings(cfg, "p1", map[string]string{"k": strings.Repeat("x", PluginSettingValueMax+1)}); err == nil {
		t.Fatal("超长值应报错")
	}
}
