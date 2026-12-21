// Command log-analyzer 是一个 MCP stdio 插件：日志聚合摘要与正则检索。
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	pluginName = "log-analyzer"
	maxLog     = 256 << 20 // 256MB
	maxLine    = 1 << 20   // 单行 1MB
)

var (
	reLevel   = regexp.MustCompile(`(?i)\b(fatal|panic|error|err|warn(?:ing)?|info|debug|trace)\b`)
	reDigits  = regexp.MustCompile(`\d+`)
	reHex     = regexp.MustCompile(`0x[0-9a-fA-F]+|[0-9a-fA-F]{8,}`)
	reGUID    = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	reSpaces  = regexp.MustCompile(`\s+`)
	timeForms = []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		time.RFC3339,
		"2006/01/02 15:04:05",
		"02/Jan/2006:15:04:05",
		"01-02 15:04:05",
		"15:04:05",
	}
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		resp := handle(req)
		if resp == nil {
			continue
		}
		b, err := json.Marshal(resp)
		if err != nil {
			continue
		}
		if _, err := out.Write(append(b, '\n')); err != nil {
			return
		}
		_ = out.Flush()
	}
}

func handle(req request) *response {
	switch req.Method {
	case "initialize":
		return result(req, map[string]interface{}{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
			"serverInfo":      map[string]string{"name": pluginName, "version": "0.1.0"},
		})
	case "notifications/initialized":
		return nil
	case "tools/list":
		return result(req, map[string]interface{}{"tools": toolDefs()})
	case "tools/call":
		return callTool(req)
	case "ping":
		return result(req, map[string]interface{}{})
	default:
		if len(req.ID) > 0 && string(req.ID) != "null" {
			return rpcFail(req, -32601, "method not found")
		}
		return nil
	}
}

func toolDefs() []map[string]interface{} {
	str := map[string]string{"type": "string"}
	return []map[string]interface{}{
		{
			"name":        "log_summary",
			"description": "日志聚合：行数、级别分布、错误 Top N（归一化）、时间范围、大小。",
			"inputSchema": map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"input": str},
				"required":   []string{"input"},
			},
		},
		{
			"name":        "log_grep",
			"description": "用正则检索日志，带行号、上下文与匹配计数。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":       str,
					"pattern":     str,
					"ignore_case": map[string]string{"type": "boolean", "description": "忽略大小写（默认 false）"},
					"limit":       map[string]string{"type": "integer", "description": "最多返回多少条匹配，默认 50"},
					"context":     map[string]string{"type": "integer", "description": "每条匹配前后附带的上下文行数，默认 0，最大 5"},
				},
				"required": []string{"input", "pattern"},
			},
		},
	}
}

func callTool(req request) (resp *response) {
	var params struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcFail(req, -32602, "invalid params")
	}
	defer func() {
		if r := recover(); r != nil {
			resp = toolError(req, fmt.Sprintf("处理 %s 时发生内部错误：%v", params.Name, r))
		}
	}()
	var out string
	var err error
	switch params.Name {
	case "log_summary":
		out, err = logSummary(params.Arguments)
	case "log_grep":
		out, err = logGrep(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

func logSummary(a map[string]interface{}) (string, error) {
	path, err := openLogPath(argString(a, "input"))
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, _ := f.Stat()
	levels := map[string]int{}
	errMsgs := map[string]int{}
	var lines, nonEmpty int
	var first, last time.Time
	sc := newLogScanner(f)
	for sc.Scan() {
		line := sc.Text()
		lines++
		if strings.TrimSpace(line) == "" {
			continue
		}
		nonEmpty++
		lv := levelOf(line)
		levels[lv]++
		if lv == "error" || lv == "fatal" {
			k := normalizeMsg(line)
			if k != "" {
				errMsgs[k]++
			}
		}
		if ts, ok := timeOf(line); ok {
			if first.IsZero() || ts.Before(first) {
				first = ts
			}
			if last.IsZero() || ts.After(last) {
				last = ts
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("读取失败：%v", err)
	}
	order := []string{"fatal", "error", "warn", "info", "debug", "trace", "other"}
	var b strings.Builder
	fmt.Fprintf(&b, "文件：%s\n大小：%s\n行数：%d（非空 %d）\n级别分布：\n", path, humanSize(st.Size()), lines, nonEmpty)
	for _, k := range order {
		if levels[k] > 0 {
			fmt.Fprintf(&b, "- %s：%d\n", k, levels[k])
		}
	}
	if !first.IsZero() {
		fmt.Fprintf(&b, "时间范围：%s ~ %s\n", first.Format("2006-01-02 15:04:05"), last.Format("2006-01-02 15:04:05"))
	}
	if len(errMsgs) > 0 {
		type kv struct {
			k string
			n int
		}
		var top []kv
		for k, n := range errMsgs {
			top = append(top, kv{k, n})
		}
		sort.Slice(top, func(i, j int) bool {
			if top[i].n != top[j].n {
				return top[i].n > top[j].n
			}
			return top[i].k < top[j].k
		})
		if len(top) > 10 {
			top = top[:10]
		}
		b.WriteString("错误 Top：\n")
		for _, x := range top {
			fmt.Fprintf(&b, "- ×%d %s\n", x.n, x.k)
		}
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func logGrep(a map[string]interface{}) (string, error) {
	path, err := openLogPath(argString(a, "input"))
	if err != nil {
		return "", err
	}
	pattern := argString(a, "pattern")
	if pattern == "" {
		return "", errors.New("pattern 不能为空")
	}
	if len(pattern) > 2000 {
		return "", errors.New("正则过长（>2000）")
	}
	if argBool(a, "ignore_case") {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("正则无效：%v", err)
	}
	limit := argInt(a, "limit", 50)
	if limit < 1 || limit > 500 {
		limit = 50
	}
	contextN := argInt(a, "context", 0)
	if contextN < 0 {
		contextN = 0
	}
	if contextN > 5 {
		contextN = 5
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	// 第一遍：统计匹配数，并记录前 limit 个匹配行号。
	var matchLines []int
	total := 0
	lineNo := 0
	sc := newLogScanner(f)
	for sc.Scan() {
		lineNo++
		if re.MatchString(sc.Text()) {
			total++
			if len(matchLines) < limit {
				matchLines = append(matchLines, lineNo)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("读取失败：%v", err)
	}
	if total == 0 {
		return "匹配 0 行", nil
	}

	// 合并上下文区间。
	type span struct{ from, to int }
	var spans []span
	for _, m := range matchLines {
		from, to := m-contextN, m+contextN
		if from < 1 {
			from = 1
		}
		if n := len(spans); n > 0 && from <= spans[n-1].to+1 {
			if to > spans[n-1].to {
				spans[n-1].to = to
			}
		} else {
			spans = append(spans, span{from, to})
		}
	}

	// 第二遍：只输出匹配及其上下文。
	if _, err := f.Seek(0, 0); err != nil {
		return "", err
	}
	matchSet := map[int]bool{}
	for _, m := range matchLines {
		matchSet[m] = true
	}
	var out []string
	si := 0
	lineNo = 0
	sc = newLogScanner(f)
	for sc.Scan() {
		lineNo++
		for si < len(spans) && lineNo > spans[si].to {
			si++
			if si < len(spans) {
				out = append(out, "  ...")
			}
		}
		if si >= len(spans) {
			break
		}
		if lineNo < spans[si].from {
			continue
		}
		mark := " "
		if matchSet[lineNo] {
			mark = ">"
		}
		out = append(out, fmt.Sprintf("%s %6d | %s", mark, lineNo, sc.Text()))
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("读取失败：%v", err)
	}
	head := fmt.Sprintf("匹配 %d 行（显示 %d 条，limit %d）", total, len(matchLines), limit)
	return head + "\n" + strings.Join(out, "\n"), nil
}

// ── 解析辅助 ──

func newLogScanner(f *os.File) *bufio.Scanner {
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	return sc
}

func openLogPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("input 不能为空")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("文件不存在：%s", abs)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("不是普通文件：%s", abs)
	}
	if st.Size() > maxLog {
		return "", fmt.Errorf("日志超过 %d MB", maxLog>>20)
	}
	return abs, nil
}

func levelOf(line string) string {
	m := reLevel.FindStringSubmatch(line)
	if m == nil {
		return "other"
	}
	lv := strings.ToLower(m[1])
	switch lv {
	case "fatal", "panic":
		return "fatal"
	case "err", "error":
		return "error"
	case "warn", "warning":
		return "warn"
	case "info":
		return "info"
	case "debug":
		return "debug"
	case "trace":
		return "trace"
	}
	return "other"
}

func normalizeMsg(line string) string {
	s := line
	if ts, ok := timeOf(s); ok {
		s = strings.Replace(s, ts.Format("2006-01-02 15:04:05"), "", 1)
	}
	s = reGUID.ReplaceAllString(s, "<guid>")
	s = reHex.ReplaceAllString(s, "<hex>")
	s = reDigits.ReplaceAllString(s, "<n>")
	s = reSpaces.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 160 {
		r := []rune(s)
		s = string(r[:160]) + "…"
	}
	return s
}

func timeOf(line string) (time.Time, bool) {
	head := line
	if len(head) > 40 {
		head = head[:40]
	}
	for _, form := range timeForms {
		if ts, err := time.Parse(form, strings.TrimSpace(head[:minInt(len(head), len(form))])); err == nil {
			return ts, true
		}
		// 尝试在行首附近找到该格式的子串
		if idx := strings.Index(head, " "); idx > 0 {
			_ = idx
		}
		l := len(form)
		if l <= len(head) {
			if ts, err := time.Parse(form, strings.TrimSpace(head[:l])); err == nil {
				return ts, true
			}
		}
	}
	// 宽松：提取 YYYY-MM-DD HH:MM:SS
	reDT := regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}`)
	if m := reDT.FindString(head); m != "" {
		if ts, err := time.Parse("2006-01-02T15:04:05", strings.Replace(m, " ", "T", 1)); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func argString(a map[string]interface{}, key string) string {
	v, _ := a[key].(string)
	return strings.TrimSpace(v)
}

func argBool(a map[string]interface{}, key string) bool {
	v, _ := a[key].(bool)
	return v
}

func argInt(a map[string]interface{}, key string, def int) int {
	switch v := a[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// ── JSON-RPC ──

func result(req request, v interface{}) *response {
	return &response{JSONRPC: "2.0", ID: req.ID, Result: v}
}

func rpcFail(req request, code int, msg string) *response {
	return &response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: code, Message: msg}}
}

func toolOK(req request, text string) *response {
	return result(req, map[string]interface{}{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": false,
	})
}

func toolError(req request, text string) *response {
	return result(req, map[string]interface{}{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": true,
	})
}
