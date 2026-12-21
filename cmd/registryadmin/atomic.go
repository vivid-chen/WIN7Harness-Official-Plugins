package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// 原子写：先写同目录临时文件，落盘后再整体替换。
// 独立插件仓库内联自主仓库 internal/core.WriteFileAtomic，避免依赖主程序内部包。
//
// 为什么必须这么做：Win7 上 os.WriteFile 是先截断再写。若写到一半磁盘满、
// 进程被杀、断电，原文件就变成半截（甚至 0 字节）。
// 改成"临时文件 + renameAtomic 替换"后，失败最多留下一个临时文件，原文件完好。
//
// 注意临时文件必须和目标同目录（跨盘 Rename 会失败）。
// 原文件的只读位会被保留（只读文件重写后不该被悄悄解开）。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	unlock := lockPath(path)
	defer unlock()
	dir := filepath.Dir(path)
	readonly := false
	if st, err := os.Stat(path); err == nil {
		readonly = st.Mode().Perm()&0o200 == 0
	}
	tmp, err := os.CreateTemp(dir, ".~w7h-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	// Win7 上不 Sync 的话，Rename 成功后掉电仍可能丢内容
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		// 权限设置失败不致命，Win7 上通常直接忽略
		_ = err
	}
	if err := renameAtomic(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	if readonly {
		// 目标原本只读：把新写的文件也置回只读（用户显式设的保护，不因写入消失）
		_ = os.Chmod(path, perm&^0o200)
	}
	return nil
}

// 进程内按路径串行化写入，避免并发写同一索引文件时后写者静默覆盖先写者。
type pathLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	pathLocksMu sync.Mutex
	pathLocks   = map[string]*pathLockEntry{}
)

func lockPath(path string) func() {
	key, err := filepath.Abs(path)
	if err != nil {
		key = path
	}
	key = strings.ToLower(filepath.Clean(key))
	pathLocksMu.Lock()
	e := pathLocks[key]
	if e == nil {
		e = &pathLockEntry{}
		pathLocks[key] = e
	}
	e.refs++
	pathLocksMu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		pathLocksMu.Lock()
		e.refs--
		if e.refs == 0 && pathLocks[key] == e {
			delete(pathLocks, key)
		}
		pathLocksMu.Unlock()
	}
}
