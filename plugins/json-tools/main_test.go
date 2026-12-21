package main

import (
	"strings"
	"testing"
)

func TestQueryPath(t *testing.T) {
	v := map[string]interface{}{"a": map[string]interface{}{"b": []interface{}{1.0, "x"}}}
	if got, ok := queryPath(v, "a.b[1]"); !ok || got != "x" {
		t.Fatalf("%v %v", got, ok)
	}
	if got, ok := queryPath(v, "/a/b/0"); !ok || got != 1.0 {
		t.Fatalf("%v %v", got, ok)
	}
	if _, ok := queryPath(v, "a.missing"); ok {
		t.Fatal("不存在的路径应返回 false")
	}
}

func TestDiffValue(t *testing.T) {
	var out []string
	diffValue("", map[string]interface{}{"a": 1.0}, map[string]interface{}{"a": 2.0}, &out)
	if len(out) != 1 || !strings.Contains(out[0], "$.a") {
		t.Fatalf("%v", out)
	}
	out = nil
	diffValue("", map[string]interface{}{"x": 1.0}, map[string]interface{}{"y": 1.0}, &out)
	if len(out) != 2 {
		t.Fatalf("新增+删除应为 2 条：%v", out)
	}
}

func TestLoadJSONArgText(t *testing.T) {
	v, err := loadJSONArg(`{"n": 12345678901234567890}`)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]interface{})
	// UseNumber 保留大整数精度
	if m["n"].(interface{ String() string }).String() != "12345678901234567890" {
		t.Fatalf("%v", m["n"])
	}
}
