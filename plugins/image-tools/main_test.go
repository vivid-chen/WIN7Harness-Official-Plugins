package main

import "testing"

func TestTargetSize(t *testing.T) {
	if w, h := targetSize(200, 100, 100, 0, 0, true); w != 100 || h != 50 {
		t.Fatalf("width only: %dx%d", w, h)
	}
	if w, h := targetSize(200, 100, 0, 0, 50, true); w != 100 || h != 50 {
		t.Fatalf("percent: %dx%d", w, h)
	}
	if w, h := targetSize(200, 100, 100, 100, 0, true); w != 100 || h != 50 {
		t.Fatalf("fit box: %dx%d", w, h)
	}
	if w, h := targetSize(200, 100, 100, 100, 0, false); w != 100 || h != 100 {
		t.Fatalf("stretch: %dx%d", w, h)
	}
	if w, h := targetSize(200, 100, 0, 0, 0, true); w != 200 || h != 100 {
		t.Fatalf("no-op: %dx%d", w, h)
	}
}
