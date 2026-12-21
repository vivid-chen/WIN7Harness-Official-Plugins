package core

import "testing"

func TestNormalizeSandboxMode(t *testing.T) {
	c := DefaultConfig()
	if c.SandboxMode != "restricted" {
		t.Fatalf("默认沙箱应为 restricted，实际 %q", c.SandboxMode)
	}
	for _, tc := range []struct{ in, want string }{
		{"", "off"},
		{"off", "off"},
		{"restricted", "restricted"},
		{"LOW", "low"},
		{"bogus", "off"},
	} {
		c := DefaultConfig()
		c.SandboxMode = tc.in
		c.Normalize()
		if c.SandboxMode != tc.want {
			t.Fatalf("SandboxMode %q -> %q，期望 %q", tc.in, c.SandboxMode, tc.want)
		}
	}
}
