// Command json-tools 是一个 MCP stdio 插件：JSON 格式化、按路径取值与结构化对比。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	pluginName = "json-tools"
	maxJSON    = 32 << 20 // 32MB
	maxDiffs   = 500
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
			"name":        "json_format",
			"description": "格式化（或压缩）JSON：可传文件路径或 JSON 文本。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"source":  map[string]string{"type": "string", "description": "文件路径，或 JSON 文本"},
					"indent":  map[string]string{"type": "integer", "description": "缩进空格数，默认 2"},
					"compact": map[string]string{"type": "boolean", "description": "压缩成一行"},
				},
				"required": []string{"source"},
			},
		},
		{
			"name":        "json_query",
			"description": "按路径取值：支持 a.b[0].c 或 JSON Pointer（/a/b/0/c）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"source": map[string]string{"type": "string", "description": "文件路径，或 JSON 文本"},
					"query":  str,
				},
				"required": []string{"source", "query"},
			},
		},
		{
			"name":        "json_diff",
			"description": "结构化对比两份 JSON，列出新增 / 删除 / 修改的路径。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"left":  map[string]string{"type": "string", "description": "文件路径，或 JSON 文本"},
					"right": map[string]string{"type": "string", "description": "文件路径，或 JSON 文本"},
				},
				"required": []string{"left", "right"},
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
	case "json_format":
		out, err = jsonFormat(params.Arguments)
	case "json_query":
		out, err = jsonQuery(params.Arguments)
	case "json_diff":
		out, err = jsonDiff(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

func jsonFormat(a map[string]interface{}) (string, error) {
	v, err := loadJSONArg(argString(a, "source"))
	if err != nil {
		return "", err
	}
	if argBool(a, "compact") {
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	indent := argInt(a, "indent", 2)
	if indent < 0 || indent > 8 {
		indent = 2
	}
	b, err := json.MarshalIndent(v, "", strings.Repeat(" ", indent))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func jsonQuery(a map[string]interface{}) (string, error) {
	v, err := loadJSONArg(argString(a, "source"))
	if err != nil {
		return "", err
	}
	q := argString(a, "query")
	got, ok := queryPath(v, q)
	if !ok {
		return "", fmt.Errorf("路径不存在：%s", q)
	}
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func jsonDiff(a map[string]interface{}) (string, error) {
	left, err := loadJSONArg(argString(a, "left"))
	if err != nil {
		return "", fmt.Errorf("left：%v", err)
	}
	right, err := loadJSONArg(argString(a, "right"))
	if err != nil {
		return "", fmt.Errorf("right：%v", err)
	}
	var diffs []string
	diffValue("", left, right, &diffs)
	if len(diffs) == 0 {
		return "两份 JSON 完全一致。", nil
	}
	note := ""
	if len(diffs) > maxDiffs {
		note = fmt.Sprintf("\n… 共 %d 处差异，只显示前 %d 处", len(diffs), maxDiffs)
		diffs = diffs[:maxDiffs]
	}
	return fmt.Sprintf("共 %d 处差异：\n%s%s", len(diffs), strings.Join(diffs, "\n"), note), nil
}

func diffValue(path string, l, r interface{}, out *[]string) {
	if len(*out) > maxDiffs*2 {
		return
	}
	label := path
	if label == "" {
		label = "$"
	}
	switch lv := l.(type) {
	case map[string]interface{}:
		rv, ok := r.(map[string]interface{})
		if !ok {
			*out = append(*out, fmt.Sprintf("~ %s：对象 → %s", label, kindOf(r)))
			return
		}
		keys := map[string]bool{}
		for k := range lv {
			keys[k] = true
		}
		for k := range rv {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			lval, lok := lv[k]
			rval, rok := rv[k]
			switch {
			case lok && !rok:
				*out = append(*out, fmt.Sprintf("- %s.%s：删除", label, k))
			case !lok && rok:
				*out = append(*out, fmt.Sprintf("+ %s.%s：新增 %s", label, k, shortJSON(rval)))
			default:
				diffValue(label+"."+k, lval, rval, out)
			}
		}
	case []interface{}:
		rv, ok := r.([]interface{})
		if !ok {
			*out = append(*out, fmt.Sprintf("~ %s：数组 → %s", label, kindOf(r)))
			return
		}
		if len(lv) != len(rv) {
			*out = append(*out, fmt.Sprintf("~ %s：数组长度 %d → %d", label, len(lv), len(rv)))
		}
		n := len(lv)
		if len(rv) < n {
			n = len(rv)
		}
		for i := 0; i < n; i++ {
			diffValue(fmt.Sprintf("%s[%d]", label, i), lv[i], rv[i], out)
		}
	default:
		if shortJSON(l) != shortJSON(r) {
			*out = append(*out, fmt.Sprintf("~ %s：%s → %s", label, shortJSON(l), shortJSON(r)))
		}
	}
}

func kindOf(v interface{}) string {
	switch v.(type) {
	case map[string]interface{}:
		return "对象"
	case []interface{}:
		return "数组"
	case nil:
		return "null"
	default:
		return "标量"
	}
}

func shortJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	s := string(b)
	if len([]rune(s)) > 80 {
		r := []rune(s)
		return string(r[:80]) + "…"
	}
	return s
}

// ── 解析 ──

// loadJSONArg 接受文件路径或 JSON 文本；数字保留原始精度。
func loadJSONArg(src string) (interface{}, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, errors.New("内容不能为空")
	}
	raw := []byte(src)
	if !strings.HasPrefix(src, "{") && !strings.HasPrefix(src, "[") && !strings.HasPrefix(src, "\"") {
		p, err := filepath.Abs(src)
		if err != nil {
			return nil, err
		}
		st, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("既不是 JSON 文本，也不是存在的文件：%s", src)
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("不是普通文件：%s", p)
		}
		if st.Size() > maxJSON {
			return nil, fmt.Errorf("JSON 文件超过 %d MB", maxJSON>>20)
		}
		raw, err = os.ReadFile(p)
		if err != nil {
			return nil, err
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("JSON 解析失败：%v", err)
	}
	// 拒绝尾随内容
	if dec.More() {
		return nil, errors.New("JSON 之后还有多余内容")
	}
	return v, nil
}

func queryPath(v interface{}, q string) (interface{}, bool) {
	q = strings.TrimSpace(q)
	if q == "" || q == "." {
		return v, true
	}
	var parts []string
	if strings.HasPrefix(q, "/") {
		for _, p := range strings.Split(strings.TrimPrefix(q, "/"), "/") {
			p = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
			parts = append(parts, p)
		}
	} else {
		norm := strings.ReplaceAll(q, "[", ".")
		norm = strings.ReplaceAll(norm, "]", "")
		for _, p := range strings.Split(norm, ".") {
			if p != "" {
				parts = append(parts, p)
			}
		}
	}
	cur := v
	for _, part := range parts {
		switch node := cur.(type) {
		case map[string]interface{}:
			nv, ok := node[part]
			if !ok {
				return nil, false
			}
			cur = nv
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(node) {
				return nil, false
			}
			cur = node[i]
		default:
			return nil, false
		}
	}
	return cur, true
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
