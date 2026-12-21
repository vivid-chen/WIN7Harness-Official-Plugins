package paths

import (
	"path/filepath"
	"testing"
)

func TestHomeOverrideAndDerivedPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WIN7HARNESS_HOME", home)
	if got := DataDir(); got != home {
		t.Fatalf("DataDir = %q", got)
	}
	if got := LocalDataDir(); got != home {
		t.Fatalf("LocalDataDir = %q", got)
	}
	if got := SessionsDir(); got != filepath.Join(home, "sessions") {
		t.Fatalf("SessionsDir = %q", got)
	}
	if got := LogPath(); got != filepath.Join(home, "harness.log") {
		t.Fatalf("LogPath = %q", got)
	}
	if got := ConfigPath(); got != filepath.Join(home, "config.json") {
		t.Fatalf("ConfigPath = %q", got)
	}
}

func TestPortableModeEnv(t *testing.T) {
	t.Setenv("WIN7HARNESS_PORTABLE", "1")
	if !PortableMode() {
		t.Fatal("WIN7HARNESS_PORTABLE=1 应启用便携模式")
	}
	t.Setenv("WIN7HARNESS_PORTABLE", "0")
	// 没有 portable.flag 时不应判定为便携模式。
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	if PortableMode() {
		t.Fatal("没有标记文件时不应判定为便携模式")
	}
}
