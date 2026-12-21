package plugin

import (
	"fmt"
	"sort"
	"strings"

	"win7harness/internal/core"
)

// CheckDependencies 检查一个已安装插件的依赖是否满足。
// 返回稳定的问题列表；空切片表示可用。
func CheckDependencies(cfg *core.Config, id string) []string {
	rec, ok := Find(cfg, id)
	if !ok {
		return []string{"插件未安装"}
	}
	m, err := ManifestFor(rec)
	if err != nil {
		return []string{"清单读取失败：" + err.Error()}
	}
	return CheckManifestDependenciesFrom(cfg, m, rec.IndexURL)
}

// CheckManifestDependencies 检查一个清单（可能尚未安装）的直接与传递依赖。
// 规则：依赖必须已安装、版本满足范围、已启用、无环。
func CheckManifestDependencies(cfg *core.Config, m *Manifest) []string {
	return CheckManifestDependenciesFrom(cfg, m, "")
}

// CheckManifestDependenciesFrom 额外校验依赖与来源索引一致：
// sourceURL 非空时，已安装依赖若记录了不同的索引来源则拒绝，避免跨源信任链。
func CheckManifestDependenciesFrom(cfg *core.Config, m *Manifest, sourceURL string) []string {
	if cfg == nil || m == nil {
		return []string{"配置或清单为空"}
	}
	sourceURL = normalizeIndexSource(sourceURL)
	graph := make(map[string]*Manifest, len(cfg.Plugins)+1)
	for _, p := range cfg.Plugins {
		if p.ID == m.ID {
			continue
		}
		if mm, err := ManifestFor(p); err == nil {
			graph[p.ID] = mm
		}
	}
	graph[m.ID] = m

	issues := make([]string, 0)
	seenIssue := make(map[string]bool)
	add := func(s string) {
		if s == "" || seenIssue[s] {
			return
		}
		seenIssue[s] = true
		issues = append(issues, s)
	}

	// 0 未访问 / 1 访问中 / 2 已完成；DFS 访问栈用于输出环路径。
	state := make(map[string]int, len(graph))
	stack := make([]string, 0, len(graph))
	var visit func(id, fromSource string)
	visit = func(id, fromSource string) {
		switch state[id] {
		case 1:
			idx := -1
			for i, s := range stack {
				if s == id {
					idx = i
					break
				}
			}
			path := id
			if idx >= 0 {
				parts := append([]string(nil), stack[idx:]...)
				parts = append(parts, id)
				path = strings.Join(parts, " → ")
			}
			add("依赖循环：" + path)
			return
		case 2:
			return
		}
		state[id] = 1
		stack = append(stack, id)
		node := graph[id]
		if node != nil {
			for _, d := range node.Dependencies {
				depRec, ok := Find(cfg, d.ID)
				if !ok {
					add(fmt.Sprintf("%s 依赖 %s %s，但未安装", id, d.ID, d.Version))
					continue
				}
				depManifest, hasManifest := graph[d.ID]
				depVersion := depRec.Version
				if hasManifest {
					depVersion = depManifest.Version
				}
				if !matchesRange(depVersion, d.Version) {
					add(fmt.Sprintf("%s 依赖 %s %s，现有版本 %s 不满足", id, d.ID, d.Version, depVersion))
				} else if !depRec.Enabled {
					add(fmt.Sprintf("%s 依赖 %s %s，但依赖未启用", id, d.ID, d.Version))
				}
				depSource := normalizeIndexSource(depRec.IndexURL)
				if fromSource != "" && depSource != "" && fromSource != depSource {
					add(fmt.Sprintf("%s 依赖 %s，但来源索引不同（%s ≠ %s）", id, d.ID, fromSource, depSource))
				}
				if hasManifest {
					visit(d.ID, depSource)
				}
			}
		}
		state[id] = 2
		stack = stack[:len(stack)-1]
	}
	visit(m.ID, sourceURL)

	sort.Strings(issues)
	return issues
}

// normalizeIndexSource 统一来源索引地址的空白与末尾斜杠，便于比较。
func normalizeIndexSource(s string) string {
	return strings.TrimRight(strings.TrimSpace(s), "/")
}

// CheckDependentsForVersion 检查把 id 换成 version 后，所有已安装依赖者的范围是否仍满足。
func CheckDependentsForVersion(cfg *core.Config, id, version string) []string {
	if cfg == nil {
		return nil
	}
	version = strings.TrimSpace(version)
	issues := make([]string, 0)
	for _, p := range cfg.Plugins {
		if p.ID == id {
			continue
		}
		m, err := ManifestFor(p)
		if err != nil {
			continue
		}
		for _, d := range m.Dependencies {
			if d.ID != id {
				continue
			}
			if !matchesRange(version, d.Version) {
				issues = append(issues, fmt.Sprintf("%s 要求 %s %s，候选版本 %s 不满足", p.ID, id, d.Version, version))
			}
		}
	}
	sort.Strings(issues)
	return issues
}

// Dependents 返回已安装插件中声明依赖 id 的插件，按 ID 排序。
// 不检查版本范围是否仍然满足；用于卸载保护，宁可多拦一次。
func Dependents(cfg *core.Config, id string) []string {
	if cfg == nil {
		return nil
	}
	id = strings.TrimSpace(id)
	out := make([]string, 0)
	for _, p := range cfg.Plugins {
		if p.ID == id {
			continue
		}
		m, err := ManifestFor(p)
		if err != nil {
			continue
		}
		for _, d := range m.Dependencies {
			if d.ID == id {
				out = append(out, p.ID)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
