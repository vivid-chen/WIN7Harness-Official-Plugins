package plugin

import "testing"

func TestParseSemverAndCompare(t *testing.T) {
	a, err := parseSemver("v1.2.3")
	if err != nil || a.String() != "1.2.3" {
		t.Fatalf("parse v1.2.3 = %v, %v", a, err)
	}
	b, err := parseSemver("1.2.4-beta+build")
	if err != nil || b.String() != "1.2.4" {
		t.Fatalf("parse prerelease = %v, %v", b, err)
	}
	if compareSemver(a, b) >= 0 {
		t.Fatalf("1.2.3 应小于 1.2.4")
	}
	if _, err := parseSemver("1.x"); err == nil {
		t.Fatalf("非法版本应报错")
	}
}

func TestMatchesRange(t *testing.T) {
	cases := []struct {
		version string
		rng     string
		want    bool
	}{
		{"1.2.3", "^1.2.0", true},
		{"2.0.0", "^1.2.0", false},
		{"1.2.9", "~1.2.0", true},
		{"1.3.0", "~1.2.0", false},
		{"1.2.3", ">=1.2.0 <2.0.0", true},
		{"2.0.0", ">=1.2.0 <2.0.0", false},
		{"1.2.3", "1.2.3", true},
		{"1.2.4", "1.2.3", false},
		{"1.2.4", "1.2", true},
		{"1.2.4", "*", true},
	}
	for _, c := range cases {
		if got := matchesRange(c.version, c.rng); got != c.want {
			t.Errorf("matchesRange(%q,%q)=%v want %v", c.version, c.rng, got, c.want)
		}
	}
}
