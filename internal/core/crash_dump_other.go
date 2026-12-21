//go:build !windows

package core

import "errors"

// WriteCrashDump 在非 Windows 平台不提供 minidump。
func WriteCrashDump(kind string) (string, error) {
	return "", errors.New("minidump 仅在 Windows 上可用")
}
