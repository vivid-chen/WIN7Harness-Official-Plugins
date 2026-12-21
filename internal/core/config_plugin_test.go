package core

import (
	"encoding/json"
	"os"
	"testing"
)

func TestPluginConfigCloneIsDeepCopy(t *testing.T) {
	c := &Config{Plugins: []PluginConfig{{ID: "a", Version: "1.0.0"}}}
	cp := c.Clone()
	cp.Plugins[0].Enabled = true
	if c.Plugins[0].Enabled {
		t.Fatal("Clone 应深拷贝 Plugins")
	}
}

func TestNormalizePlugins(t *testing.T) {
	c := &Config{
		WorkDir: t.TempDir(),
		Plugins: []PluginConfig{
			{ID: "ok", Version: "1.0.0"},
			{ID: "ok", Version: "2.0.0"}, // 重复
			{ID: "Bad ID", Version: "1.0.0"},
			{ID: "", Version: "1.0.0"},
			{ID: "no-version", Version: ""},
			{ID: " spaced ", Version: " 1.2.3 ", Source: " local ", IndexURL: " https://example.com/index.json ", PreviousIndexURL: " https://old.example.com/index.json "},
		},
	}
	c.Normalize()
	if len(c.Plugins) != 2 {
		t.Fatalf("unexpected plugins: %+v", c.Plugins)
	}
	if c.Plugins[0].ID != "ok" || c.Plugins[1].ID != "spaced" {
		t.Fatalf("unexpected order/content: %+v", c.Plugins)
	}
	if c.Plugins[1].Version != "1.2.3" || c.Plugins[1].Source != "local" {
		t.Fatalf("应清理空白：%+v", c.Plugins[1])
	}
	if c.Plugins[1].IndexURL != "https://example.com/index.json" || c.Plugins[1].PreviousIndexURL != "https://old.example.com/index.json" {
		t.Fatalf("应清理索引来源空白：%+v", c.Plugins[1])
	}
}

func TestPluginIndexKeysCloneAndNormalize(t *testing.T) {
	c := &Config{
		WorkDir:        t.TempDir(),
		PluginIndexURL: "  https://example.com/index.json  ",
		PluginIndexKeys: []PluginIndexKey{
			{KeyID: "official", Pubkey: "reserved"},
			{KeyID: " private ", Pubkey: " abc "},
			{KeyID: "PRIVATE", Pubkey: "dup"},
			{KeyID: "", Pubkey: "x"},
			{KeyID: "empty", Pubkey: " "},
		},
	}
	cp := c.Clone()
	cp.PluginIndexKeys[0].KeyID = "changed"
	if c.PluginIndexKeys[0].KeyID != "official" {
		t.Fatal("Clone 应深拷贝 PluginIndexKeys")
	}
	c.Normalize()
	if c.PluginIndexURL != "https://example.com/index.json" {
		t.Fatalf("url=%q", c.PluginIndexURL)
	}
	if len(c.PluginIndexKeys) != 1 {
		t.Fatalf("keys=%+v", c.PluginIndexKeys)
	}
	if c.PluginIndexKeys[0].KeyID != "private" || c.PluginIndexKeys[0].Pubkey != "abc" {
		t.Fatalf("key=%+v", c.PluginIndexKeys[0])
	}
}

func TestOldConfigWithoutPluginsLoads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WIN7HARNESS_HOME", home)
	if err := os.MkdirAll(DataDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	// 0.9.0 代表 1.0.0 之前的旧配置；版本号本身不参与迁移判断，只用于模拟旧文件。
	old := []byte(`{"version":"0.9.0","model":"m","providers":[{"id":"custom","name":"c"}]}`)
	if err := os.WriteFile(ConfigPath(), old, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := Load()
	if len(cfg.Plugins) != 0 {
		t.Fatalf("旧配置不应产生插件：%+v", cfg.Plugins)
	}
	// 保存后应能往返。
	cfg.Plugins = append(cfg.Plugins, PluginConfig{ID: "a", Version: "1.0.0", Enabled: false})
	if err := cfg.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	var back Config
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(back.Plugins) != 1 || back.Plugins[0].ID != "a" {
		t.Fatalf("plugins 未往返：%+v", back.Plugins)
	}
}
