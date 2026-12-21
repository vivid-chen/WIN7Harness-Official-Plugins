package core

import (
	"strconv"
	"strings"
	"sync"
)

var (
	cfgMu   sync.RWMutex
	current *Config

	// configReadOnly 表示本次启动读取 config.json 失败（锁/ACL/网络盘/空文件）。
	// 此时内存里是默认配置，绝不能自动保存，否则会用默认值覆盖用户原配置。
	configReadOnly bool

	// 便携模式的解锁状态，和配置一起由 cfgMu 保护。
	// portablePassword 只在内存里；程序退出即消失。
	portablePassword string
	portableLocked   bool
)

// lastConfigErr 最近一次配置加载的异常说明（v1.29）。正常加载时会被清空。
var lastConfigErr string

// ConfigLoadError 返回配置加载异常说明；空串表示正常。
func ConfigLoadError() string {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return lastConfigErr
}

// ConfigReadOnly 表示本次启动的配置读取失败，内存里是默认值。
// 此时任何保存都可能覆盖用户原配置，调用方必须跳过自动保存。
func ConfigReadOnly() bool {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return configReadOnly
}

// TakeConfigLoadError 读走并清空异常说明（界面播报一次即可）。
func TakeConfigLoadError() string {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	msg := lastConfigErr
	lastConfigErr = ""
	return msg
}

// HooksSnapshot 返回钩子配置的副本：界面线程可能正在增删钩子，
// 工具执行线程若直接引用切片会与 append 发生数据竞争。
func HooksSnapshot() []Hook {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	if current == nil {
		return nil
	}
	out := make([]Hook, len(current.Hooks))
	copy(out, current.Hooks)
	return out
}

// Get 返回当前进程内配置（只读用途，调用方不要修改其字段）。
func Get() *Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	if current == nil {
		return DefaultConfig()
	}
	return current
}

// ProviderByID 按 ID 查端点，供会话级模型覆盖使用（不同模型可能落在不同端点上）。
func (c *Config) ProviderByID(id string) (Provider, bool) {
	if strings.TrimSpace(id) == "" {
		return Provider{}, false
	}
	for _, p := range c.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// TouchRecentDir 把目录提到最近使用列表头部（上限 8 条，去重）。
func (c *Config) TouchRecentDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	out := []string{dir}
	for _, d := range c.RecentDirs {
		if !strings.EqualFold(d, dir) {
			out = append(out, d)
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	c.RecentDirs = out
}

// Provider 返回当前生效端点。
func (c *Config) Provider() Provider {
	if c.ActiveProvider < 0 || c.ActiveProvider >= len(c.Providers) {
		c.Normalize()
	}
	return c.Providers[c.ActiveProvider]
}

// Is386 判断当前二进制是否为 32 位构建。
func Is386() bool { return strconv.IntSize == 32 }
