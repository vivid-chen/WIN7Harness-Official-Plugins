package core

import (
	"path/filepath"
	"strings"
	"sync"
)

// 进程内按路径串行化写入。
//
// 多会话并行时两个引擎可能同时写同一个文件：各自先读、再算 diff、再原子替换，
// 后写者会静默覆盖先写者。OpenCode 也在 edit/write 工具上用同样粒度的信号量；
// 这里把锁放进原子写入口，覆盖 write_file / edit_file / apply_patch / Office 等
// 所有走 WriteFileAtomic 的路径。
// 锁表按引用计数回收：长跑进程写过的路径不会再无限累积 map 项。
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
