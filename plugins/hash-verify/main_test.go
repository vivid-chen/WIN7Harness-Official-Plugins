package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseManifestLine(t *testing.T) {
	line := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  dir/a.txt"
	e, err := parseManifestLine(line)
	if err != nil || e.Path != "dir/a.txt" || len(e.Hash) != 64 {
		t.Fatalf("%v %+v", err, e)
	}
	if _, err := parseManifestLine("not-a-line"); err == nil {
		t.Fatal("应拒绝非法行")
	}
	bin := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef *b.txt"
	if e, err := parseManifestLine(bin); err != nil || e.Path != "b.txt" {
		t.Fatalf("binary mode: %v %+v", err, e)
	}
}

func TestHashMakeAndCheck(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "files")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "manifest.txt")
	res, err := hashMake(map[string]interface{}{"paths": []interface{}{sub}, "output": out})
	if err != nil || !strings.Contains(res, "manifest.txt") {
		t.Fatalf("%v %s", err, res)
	}
	check, err := hashCheck(map[string]interface{}{"manifest": out})
	if err != nil || !strings.Contains(check, "通过 1") || !strings.Contains(check, "缺失 0") {
		t.Fatalf("%v %s", err, check)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	check, _ = hashCheck(map[string]interface{}{"manifest": out})
	if !strings.Contains(check, "不匹配/失败 1") {
		t.Fatalf("应检测到不匹配：%s", check)
	}
}
