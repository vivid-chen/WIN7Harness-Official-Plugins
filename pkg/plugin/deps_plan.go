package plugin

import (
	"fmt"
	"sort"
	"strings"

	"win7harness/internal/core"
)

// 依赖安装步骤的动作。
const (
	DependencyInstallAction = "install"
	DependencyEnableAction  = "enable"
)

// DependencyStep 是满足某个市场插件依赖所需的一步。
type DependencyStep struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Action  string `json:"action"` // install | enable
}

// DependencyPlan 是按顺序执行的依赖步骤与无法自动解决的问题。
type DependencyPlan struct {
	Steps  []DependencyStep `json:"steps"`
	Issues []string         `json:"issues"`
}

// PlanDependencyInstall 解析从索引安装 id@version 所需的依赖。
// 只规划“缺失安装”和“已安装但未启用”；版本不满足、跨索引源、环直接报问题，
// 不擅自升级或替换用户已安装的版本。
func PlanDependencyInstall(cfg *core.Config, idx *Index, id, version, sourceURL string) DependencyPlan {
	plan := DependencyPlan{}
	if cfg == nil || idx == nil {
		plan.Issues = []string{"配置或索引为空"}
		return plan
	}
	id = strings.TrimSpace(id)
	version = strings.TrimSpace(version)
	var target IndexVersion
	var ok bool
	if version == "" {
		target, ok = SelectCompatibleVersion(idx, id, "*")
	} else {
		_, target, ok = FindIndexVersion(idx, id, version)
	}
	if !ok {
		plan.Issues = []string{fmt.Sprintf("索引中没有 %s 的可用版本", id)}
		return plan
	}
	sourceURL = normalizeIndexSource(sourceURL)

	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := map[string]int{}
	resolved := map[string]string{}
	stack := make([]string, 0, 8)
	issueSeen := map[string]bool{}
	stepSeen := map[string]bool{}
	addIssue := func(s string) {
		if s != "" && !issueSeen[s] {
			issueSeen[s] = true
			plan.Issues = append(plan.Issues, s)
		}
	}
	addStep := func(action, depID, depVersion string) {
		key := action + "\x00" + depID
		if stepSeen[key] {
			return
		}
		stepSeen[key] = true
		plan.Steps = append(plan.Steps, DependencyStep{ID: depID, Version: depVersion, Action: action})
	}

	var visit func(depID, constraint string)
	visit = func(depID, constraint string) {
		switch state[depID] {
		case visiting:
			cycle := depID
			for i, s := range stack {
				if s == depID {
					parts := append([]string(nil), stack[i:]...)
					parts = append(parts, depID)
					cycle = strings.Join(parts, " → ")
					break
				}
			}
			addIssue("依赖循环：" + cycle)
			return
		case done:
			if v := resolved[depID]; v != "" && !matchesRange(v, constraint) {
				addIssue(fmt.Sprintf("%s 的依赖约束冲突：%s 已解析为 %s，又要求 %s", id, depID, v, constraint))
			}
			return
		}
		state[depID] = visiting
		stack = append(stack, depID)
		defer func() {
			state[depID] = done
			stack = stack[:len(stack)-1]
		}()

		if rec, installed := Find(cfg, depID); installed {
			resolved[depID] = rec.Version
			if !matchesRange(rec.Version, constraint) {
				addIssue(fmt.Sprintf("%s 需要 %s %s，已安装 %s 不满足（请先手动升级/回滚）", id, depID, constraint, rec.Version))
				return
			}
			if sourceURL != "" && strings.TrimSpace(rec.IndexURL) != "" && normalizeIndexSource(rec.IndexURL) != sourceURL {
				addIssue(fmt.Sprintf("%s 依赖 %s，但来源索引不同（%s ≠ %s）", id, depID, sourceURL, normalizeIndexSource(rec.IndexURL)))
				return
			}
			m, err := ManifestFor(rec)
			if err != nil {
				addIssue(fmt.Sprintf("%s 的清单不可用：%v", depID, err))
				return
			}
			for _, d := range m.Dependencies {
				visit(d.ID, d.Version)
			}
			if !rec.Enabled {
				addStep(DependencyEnableAction, depID, rec.Version)
			}
			return
		}

		v, found := SelectVersion(idx, depID, constraint)
		if !found {
			addIssue(fmt.Sprintf("%s 依赖 %s %s，但索引里没有满足的版本", id, depID, constraint))
			return
		}
		resolved[depID] = v.Version
		for _, d := range v.Dependencies {
			visit(d.ID, d.Version)
		}
		addStep(DependencyInstallAction, depID, v.Version)
		addStep(DependencyEnableAction, depID, v.Version)
	}

	for _, d := range target.Dependencies {
		visit(d.ID, d.Version)
	}
	sort.Strings(plan.Issues)
	return plan
}
