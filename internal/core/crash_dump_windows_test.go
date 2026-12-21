//go:build windows

package core

import (
	"os"
	"strings"
	"testing"
)

func TestWriteCrashDumpCreatesFile(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	p, err := WriteCrashDump("unit-test")
	if err != nil {
		t.Fatalf("WriteCrashDump: %v", err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() == 0 {
		t.Fatal("minidump 为空")
	}
	if !strings.HasPrefix(st.Name(), "crash-") || !strings.HasSuffix(st.Name(), ".dmp") {
		t.Fatalf("dump 文件名异常: %s", st.Name())
	}
}
