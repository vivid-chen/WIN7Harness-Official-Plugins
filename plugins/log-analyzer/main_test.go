package main

import "testing"

func TestLevelOf(t *testing.T) {
	cases := map[string]string{
		"2026-01-01 ERROR boom": "error",
		"WARN x":                "warn",
		"panic: y":              "fatal",
		"plain":                 "other",
	}
	for in, want := range cases {
		if got := levelOf(in); got != want {
			t.Fatalf("%q -> %s want %s", in, got, want)
		}
	}
}

func TestNormalizeMsg(t *testing.T) {
	a := normalizeMsg("2026-12-14 10:00:03 ERROR failed id=123 at 0xAB12")
	b := normalizeMsg("2026-12-14 10:00:05 ERROR failed id=456 at 0xFF99")
	if a != b {
		t.Fatalf("%q != %q", a, b)
	}
}

func TestTimeOf(t *testing.T) {
	if ts, ok := timeOf("2026-12-14 10:00:01 INFO x"); !ok || ts.Hour() != 10 {
		t.Fatalf("%v %v", ts, ok)
	}
	if _, ok := timeOf("no timestamp here"); ok {
		t.Fatal("无时间戳应返回 false")
	}
}
