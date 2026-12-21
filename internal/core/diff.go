package core

import (
	"fmt"
	"strings"
)

// 轻量行级 diff：用于写盘前的差异预览。纯标准库，不做三方依赖。
// 采用 LCS 动态规划，超过阈值时降级为"整段替换"式展示，避免大文件卡顿。

const (
	diffMaxLines   = 4000 // 参与 LCS 的最大行数，超出则降级
	diffMaxOutput  = 200  // 输出最大行数
	diffContextRow = 3    // 上下文行数
)

type diffOp struct {
	kind byte // ' ' 相同, '-' 删除, '+' 新增
	text string
}

// UnifiedDiff 生成统一格式差异，带行号与上下文裁剪。
func UnifiedDiff(oldText, newText, path string, contextRows int) string {
	if contextRows <= 0 {
		contextRows = diffContextRow
	}
	oldLines := splitLines(oldText)
	newLines := splitLines(newText)

	var ops []diffOp
	if len(oldLines) > diffMaxLines || len(newLines) > diffMaxLines {
		ops = append(ops, diffOp{'@', fmt.Sprintf("文件较大（%d → %d 行），按整段替换展示", len(oldLines), len(newLines))})
		for _, l := range oldLines {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range newLines {
			ops = append(ops, diffOp{'+', l})
		}
	} else {
		ops = lcsDiff(oldLines, newLines)
	}

	// 统计改动规模
	added, removed := 0, 0
	for _, o := range ops {
		if o.kind == '+' {
			added++
		} else if o.kind == '-' {
			removed++
		}
	}

	var b strings.Builder
	b.WriteString(path + "\n")
	b.WriteString(fmt.Sprintf("@@ +%d 行 / -%d 行 @@\n", added, removed))

	// 只保留改动附近的行
	keep := make([]bool, len(ops))
	for i, o := range ops {
		if o.kind == ' ' {
			continue
		}
		lo, hi := i-contextRows, i+contextRows
		if lo < 0 {
			lo = 0
		}
		if hi >= len(ops) {
			hi = len(ops) - 1
		}
		for j := lo; j <= hi; j++ {
			keep[j] = true
		}
	}

	outLines := 0
	skipped := false
	for i, o := range ops {
		if !keep[i] {
			if !skipped {
				b.WriteString("…\n")
				skipped = true
			}
			continue
		}
		skipped = false
		if outLines >= diffMaxOutput {
			b.WriteString("…（差异过长，已截断）\n")
			break
		}
		b.WriteString(string(o.kind) + o.text + "\n")
		outLines++
	}
	if added == 0 && removed == 0 {
		b.WriteString("（内容无变化）\n")
	}
	return b.String()
}

// DiffLine 是结构化差异里的一行。OldNo/NewNo 为 0 表示该侧没有对应行。
// Prefix: ' ' 上下文, '-' 删除, '+' 新增, '@' 说明行。
type DiffLine struct {
	OldNo, NewNo int
	Prefix       byte
	Text         string
}

// DiffHunk 是一段连续改动（含前后 contextRows 行上下文）。
type DiffHunk struct {
	Title string
	Lines []DiffLine
}

// DiffHunks 与 UnifiedDiff 用同一套 LCS，但保留行号与 hunk 边界，
// 供界面渲染带行号/配色的差异，并支持逐 hunk 接受或拒绝。
func DiffHunks(oldText, newText, path string, contextRows int) []DiffHunk {
	if contextRows <= 0 {
		contextRows = diffContextRow
	}
	oldLines, newLines := splitLines(oldText), splitLines(newText)
	var ops []diffOp
	if len(oldLines) > diffMaxLines || len(newLines) > diffMaxLines {
		ops = append(ops, diffOp{'@', fmt.Sprintf("文件较大（%d → %d 行），按整段替换展示", len(oldLines), len(newLines))})
		for _, l := range oldLines {
			ops = append(ops, diffOp{'-', l})
		}
		for _, l := range newLines {
			ops = append(ops, diffOp{'+', l})
		}
	} else {
		ops = lcsDiff(oldLines, newLines)
	}
	if len(ops) == 0 {
		return nil
	}

	type numbered struct {
		op           diffOp
		oldNo, newNo int
	}
	seq := make([]numbered, len(ops))
	on, nn, changed := 1, 1, 0
	for i, op := range ops {
		n := numbered{op: op}
		switch op.kind {
		case ' ':
			n.oldNo, n.newNo = on, nn
			on++
			nn++
		case '-':
			n.oldNo, n.newNo = on, 0
			on++
			changed++
		case '+':
			n.oldNo, n.newNo = 0, nn
			nn++
			changed++
		default:
			changed++
		}
		seq[i] = n
	}
	if changed == 0 {
		return nil
	}

	// 把每个改动点向前后扩 contextRows，重叠的区间并成一个 hunk。
	type span struct{ lo, hi int }
	var spans []span
	for i, op := range ops {
		if op.kind == ' ' {
			continue
		}
		lo, hi := i-contextRows, i+contextRows+1
		if lo < 0 {
			lo = 0
		}
		if hi > len(ops) {
			hi = len(ops)
		}
		if n := len(spans); n > 0 && lo <= spans[n-1].hi {
			if hi > spans[n-1].hi {
				spans[n-1].hi = hi
			}
		} else {
			spans = append(spans, span{lo, hi})
		}
	}

	var out []DiffHunk
	total := 0
	for _, sp := range spans {
		h := DiffHunk{}
		oldStart, newStart, oc, nc := 0, 0, 0, 0
		for _, n := range seq[sp.lo:sp.hi] {
			if n.oldNo > 0 {
				if oldStart == 0 {
					oldStart = n.oldNo
				}
				oc++
			}
			if n.newNo > 0 {
				if newStart == 0 {
					newStart = n.newNo
				}
				nc++
			}
		}
		h.Title = fmt.Sprintf("@@ -%d,%d +%d,%d @@ %s", oldStart, oc, newStart, nc, path)
		for _, n := range seq[sp.lo:sp.hi] {
			if total >= diffMaxOutput {
				h.Lines = append(h.Lines, DiffLine{Prefix: '@', Text: "…（差异过长，已截断）"})
				out = append(out, h)
				return out
			}
			h.Lines = append(h.Lines, DiffLine{OldNo: n.oldNo, NewNo: n.newNo, Prefix: n.op.kind, Text: n.op.text})
			total++
		}
		out = append(out, h)
	}
	return out
}

// DiffStat 返回新增/删除行数，用于判断是否值得打断用户。
func DiffStat(oldText, newText string) (added, removed int) {
	oldLines := splitLines(oldText)
	newLines := splitLines(newText)
	if len(oldLines) > diffMaxLines || len(newLines) > diffMaxLines {
		return len(newLines), len(oldLines)
	}
	for _, o := range lcsDiff(oldLines, newLines) {
		if o.kind == '+' {
			added++
		} else if o.kind == '-' {
			removed++
		}
	}
	return added, removed
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// lcsDiff 行级 LCS 差异。使用 Hirschberg 分治，内存 O(min(n,m))，
// 避免旧实现 4000×4000 int32 矩阵约 64MB 的峰值（32 位进程容易 OOM）。
func lcsDiff(a, b []string) []diffOp {
	n, m := len(a), len(b)
	pre := 0
	for pre < n && pre < m && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < n-pre && suf < m-pre && a[n-1-suf] == b[m-1-suf] {
		suf++
	}

	ops := make([]diffOp, 0, n+m)
	for i := 0; i < pre; i++ {
		ops = append(ops, diffOp{' ', a[i]})
	}
	ops = append(ops, lcsDiffRange(a[pre:n-suf], b[pre:m-suf])...)
	for i := n - suf; i < n; i++ {
		ops = append(ops, diffOp{' ', a[i]})
	}
	return ops
}

func lcsDiffRange(a, b []string) []diffOp {
	if len(a) == 0 {
		out := make([]diffOp, 0, len(b))
		for _, l := range b {
			out = append(out, diffOp{'+', l})
		}
		return out
	}
	if len(b) == 0 {
		out := make([]diffOp, 0, len(a))
		for _, l := range a {
			out = append(out, diffOp{'-', l})
		}
		return out
	}
	if len(a) == 1 {
		for idx, l := range b {
			if l == a[0] {
				out := make([]diffOp, 0, len(b))
				for _, x := range b[:idx] {
					out = append(out, diffOp{'+', x})
				}
				out = append(out, diffOp{' ', a[0]})
				for _, x := range b[idx+1:] {
					out = append(out, diffOp{'+', x})
				}
				return out
			}
		}
		out := []diffOp{{'-', a[0]}}
		for _, x := range b {
			out = append(out, diffOp{'+', x})
		}
		return out
	}
	if len(b) == 1 {
		for idx, l := range a {
			if l == b[0] {
				out := make([]diffOp, 0, len(a))
				for _, x := range a[:idx] {
					out = append(out, diffOp{'-', x})
				}
				out = append(out, diffOp{' ', b[0]})
				for _, x := range a[idx+1:] {
					out = append(out, diffOp{'-', x})
				}
				return out
			}
		}
		out := make([]diffOp, 0, len(a)+1)
		for _, x := range a {
			out = append(out, diffOp{'-', x})
		}
		out = append(out, diffOp{'+', b[0]})
		return out
	}

	mid := len(a) / 2
	left := lcsPrefixLengths(a[:mid], b)
	right := lcsSuffixLengths(a[mid:], b)
	split := 0
	best := -1
	for k := 0; k <= len(b); k++ {
		v := left[k] + right[k]
		if v > best {
			best = v
			split = k
		}
	}
	out := lcsDiffRange(a[:mid], b[:split])
	out = append(out, lcsDiffRange(a[mid:], b[split:])...)
	return out
}

// lcsPrefixLengths[j] 是 a 与 b[:j] 的 LCS 长度，二维压成一维。
func lcsPrefixLengths(a, b []string) []int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		cur[0] = 0
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	return prev
}

// lcsSuffixLengths[j] 是 a 与 b[j:] 的 LCS 长度。
func lcsSuffixLengths(a, b []string) []int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for i := len(a) - 1; i >= 0; i-- {
		cur[len(b)] = 0
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				cur[j] = prev[j+1] + 1
			} else if prev[j] >= cur[j+1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j+1]
			}
		}
		prev, cur = cur, prev
	}
	return prev
}
