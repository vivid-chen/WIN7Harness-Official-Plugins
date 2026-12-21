//go:build !windows

package main

import "os"

func renameAtomic(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }
