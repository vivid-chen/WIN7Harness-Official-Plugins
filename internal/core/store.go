package core

// —— 三份落盘清单（设备表 / 守护规则 / 定时任务）共用的存储基座 ——
//
// 审计结论（重构方案第五节 #4）：watch / schedule / devices 三个 Store
// 各复制一份 Load / Quarantine / Save / 锁，缺陷修了三遍
// （CR-P1-5 加锁防 concurrent map access、CR-P2-10 原子化、CR-P0-x 崩溃隔离）。
// 这里合并成两处：读盘坏盘隔离（Quarantine + 用户可读的 LoadErr）、原子写（WriteFileAtomic）。
// 结构体形状与业务方法留在各自文件；权限统一 0600（内部含路径/提示词等敏感信息）。
import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// 三份清单（设备/守护/定时）共用进程级缓存：
// 以前每个 UI/HTTP 请求都 Load 一次，拿到不同的 Store 实例和不同的锁，
// 并发读改写就是 last-writer-wins。
var (
	storeMu    sync.Mutex
	storeCache = map[string]interface{}{}

	storeReadOnlyMu sync.Mutex
	storeReadOnly   = map[string]bool{}
)

func storeKey(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}

// cachedStore 返回同一路径的唯一 Store 实例；load 只在首次调用时执行。
func cachedStore(path string, load func() interface{}) interface{} {
	key := storeKey(path)
	storeMu.Lock()
	defer storeMu.Unlock()
	if v, ok := storeCache[key]; ok {
		return v
	}
	v := load()
	storeCache[key] = v
	return v
}

// ResetStoreCache 清空进程级 Store 缓存，模拟“进程重启后重新读盘”。
// 仅用于测试/自检；正常运行时同一个路径必须复用同一个实例。
func ResetStoreCache() { resetStoreCache() }

// resetStoreCache 清空缓存（测试/自检用）。
func resetStoreCache() {
	storeMu.Lock()
	storeCache = map[string]interface{}{}
	storeMu.Unlock()
	storeReadOnlyMu.Lock()
	storeReadOnly = map[string]bool{}
	storeReadOnlyMu.Unlock()
}

func markStoreReadOnly(path string) {
	key := storeKey(path)
	storeReadOnlyMu.Lock()
	storeReadOnly[key] = true
	storeReadOnlyMu.Unlock()
}

func storeIsReadOnly(path string) bool {
	key := storeKey(path)
	storeReadOnlyMu.Lock()
	defer storeReadOnlyMu.Unlock()
	return storeReadOnly[key]
}

// loadStoreFile 读取并解析清单文件。
//
//	found=true                      → 解析成功，v 已被填充，调用方按正常路径继续
//	found=false 且 loadErr==""      → 文件不存在，调用方按空清单处理（不报错）
//	found=false 且 loadErr!=""      → 文件损坏/为空/读取失败；损坏与空文件会 Quarantine
//	                                  改名备份，读取失败则进入只读保护，返回用户可读原因
//
// badMsgFmt 是形如 "守护规则损坏，已备份为 %s" 的完整模板，%s 填备份文件名。
func loadStoreFile(path, badMsgFmt string, v interface{}) (found bool, loadErr string) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, ""
		}
		// 被占用/ACL 拒绝/路径是目录：不能当成“没有清单”，否则下一次保存
		// 会用空表覆盖原文件。进入只读保护，让 UI 明确报错。
		markStoreReadOnly(path)
		return false, "读取清单失败（已进入只读保护，不会覆盖原文件）：" + err.Error()
	}
	if len(data) == 0 {
		// 0 字节通常是写盘中断/杀软清空：先留证据，再允许重新创建。
		if bak, qerr := Quarantine(path); qerr == nil {
			return false, fmt.Sprintf("清单为空，已备份为 %s", filepath.Base(bak))
		}
		markStoreReadOnly(path)
		return false, "清单为空且无法备份（已进入只读保护）：" + path
	}
	if err := json.Unmarshal(data, v); err == nil {
		return true, ""
	}
	if bak, qerr := Quarantine(path); qerr == nil {
		return false, fmt.Sprintf(badMsgFmt, filepath.Base(bak))
	}
	return false, fmt.Sprintf(badMsgFmt, "（.bad 备份失败：文件可能被占用）")
}

// writeStoreAtomic 原子写入：MkdirAll → MarshalIndent → WriteFileAtomic。
// 权限固定 0600（清单内容含工作区路径/提示词/设备哈希，不该被同机其它用户读）。
func writeStoreAtomic(path string, v interface{}) error {
	if path == "" {
		return fmt.Errorf("未指定清单路径")
	}
	if storeIsReadOnly(path) {
		return fmt.Errorf("清单之前读取失败，已进入只读保护，拒绝覆盖：%s", path)
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, data, 0o600)
}
