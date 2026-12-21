package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStoreLoadIsCachedPerPath(t *testing.T) {
	resetStoreCache()
	defer resetStoreCache()
	path := filepath.Join(t.TempDir(), "devices.json")

	a := LoadDevices(path)
	b := LoadDevices(path)
	if a != b {
		t.Fatal("同一路径应返回同一个 Store 实例，否则并发读改写会互相覆盖")
	}
}

func TestStoreReadFailureEntersReadOnly(t *testing.T) {
	resetStoreCache()
	defer resetStoreCache()
	path := filepath.Join(t.TempDir(), "devices.json")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}

	ds := LoadDevices(path)
	if ds.LoadErr == "" {
		t.Fatal("读取失败必须给出可见原因")
	}
	if err := ds.Save(); err == nil {
		t.Fatal("读取失败后不允许用空表覆盖原文件")
	}
}

func TestLoadSchedulesToleratesNullItem(t *testing.T) {
	resetStoreCache()
	defer resetStoreCache()
	path := filepath.Join(t.TempDir(), "schedules.json")
	if err := os.WriteFile(path, []byte(`{"items":[null]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st := LoadSchedules(path)
	if st == nil {
		t.Fatal("LoadSchedules 返回 nil")
	}
	if len(st.Items) != 1 || st.Items[0] != nil {
		t.Fatalf("应保留 null 项但不 panic，实际 %#v", st.Items)
	}
}
