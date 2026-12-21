// Command csv-tools 是一个 MCP stdio 插件：CSV 统计、格式转换与清洗。
package main

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

const (
	pluginName = "csv-tools"
	maxCSV     = 64 << 20
	maxRows    = 500000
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
			"name":        "csv_stats",
			"description": "统计 CSV：行数、列名、每列类型/空值/唯一值/范围/Top 值。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":     str,
					"delimiter": map[string]string{"type": "string", "description": "分隔符，默认逗号"},
					"encoding":  map[string]string{"type": "string", "description": "auto（默认）/ utf-8 / gbk"},
				},
				"required": []string{"input"},
			},
		},
		{
			"name":        "csv_convert",
			"description": "CSV ↔ JSON / TSV 转换；JSON 输入为对象数组或二维数组。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":          str,
					"output":         str,
					"to":             map[string]string{"type": "string", "description": "json / csv / tsv，默认按输出扩展名"},
					"delimiter":      map[string]string{"type": "string", "description": "输入 CSV 分隔符，默认逗号"},
					"out_delimiter":  map[string]string{"type": "string", "description": "输出分隔符（csv/tsv 时）"},
					"encoding":       map[string]string{"type": "string", "description": "输入编码：auto / utf-8 / gbk"},
					"output_encoding": map[string]string{"type": "string", "description": "输出编码：utf-8（默认）/ gbk"},
					"header":         map[string]string{"type": "boolean", "description": "CSV 是否有表头（默认 true）"},
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "csv_clean",
			"description": "清洗 CSV：去首尾空白、去空行、去重，并写出新文件。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":         str,
					"output":        str,
					"dedupe":        map[string]string{"type": "boolean", "description": "去重（默认 true）"},
					"trim":          map[string]string{"type": "boolean", "description": "去首尾空白（默认 true）"},
					"drop_empty":    map[string]string{"type": "boolean", "description": "删除全空行（默认 true）"},
					"delimiter":     map[string]string{"type": "string", "description": "分隔符，默认逗号"},
					"encoding":      map[string]string{"type": "string", "description": "输入编码：auto / utf-8 / gbk"},
					"output_encoding": map[string]string{"type": "string", "description": "输出编码：utf-8（默认）/ gbk"},
				},
				"required": []string{"input", "output"},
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
	case "csv_stats":
		out, err = csvStats(params.Arguments)
	case "csv_convert":
		out, err = csvConvert(params.Arguments)
	case "csv_clean":
		out, err = csvClean(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

func csvStats(a map[string]interface{}) (string, error) {
	path, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	raw, err := readTextFile(path, argString(a, "encoding"))
	if err != nil {
		return "", err
	}
	rows, err := parseCSV(raw, delimArg(a, "delimiter", ','))
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "CSV 为空。", nil
	}
	header := rows[0]
	data := rows[1:]
	width := len(header)
	for _, r := range data {
		if len(r) > width {
			width = len(r)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "文件：%s\n行数：%d（表头 1 + 数据 %d），列数：%d\n列统计：\n", path, len(rows), len(data), width)
	for col := 0; col < width; col++ {
		name := ""
		if col < len(header) {
			name = strings.TrimSpace(header[col])
		}
		if name == "" {
			name = fmt.Sprintf("col_%d", col+1)
		}
		empty := 0
		counts := map[string]int{}
		isInt, isFloat := true, true
		var minF, maxF float64
		haveNum := false
		for _, r := range data {
			v := ""
			if col < len(r) {
				v = strings.TrimSpace(r[col])
			}
			if v == "" {
				empty++
				continue
			}
			counts[v]++
			if _, err := strconv.ParseInt(v, 10, 64); err != nil {
				isInt = false
			}
			if f, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", ""), 64); err != nil {
				isFloat = false
			} else {
				if !haveNum || f < minF {
					minF = f
				}
				if !haveNum || f > maxF {
					maxF = f
				}
				haveNum = true
			}
		}
		typ := "text"
		if isInt {
			typ = "int"
		} else if isFloat {
			typ = "float"
		}
		line := fmt.Sprintf("- %s：%s，空 %d，唯一 %d", name, typ, empty, len(counts))
		if haveNum && (isInt || isFloat) {
			line += fmt.Sprintf("，范围 %s ~ %s", trimNum(minF), trimNum(maxF))
		}
		type kv struct {
			k string
			n int
		}
		var top []kv
		for k, n := range counts {
			top = append(top, kv{k, n})
		}
		sort.Slice(top, func(i, j int) bool {
			if top[i].n != top[j].n {
				return top[i].n > top[j].n
			}
			return top[i].k < top[j].k
		})
		if len(top) > 3 {
			top = top[:3]
		}
		if len(top) > 0 {
			var parts []string
			for _, x := range top {
				parts = append(parts, x.k+"×"+strconv.Itoa(x.n))
			}
			line += "，Top：" + strings.Join(parts, "、")
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func csvConvert(a map[string]interface{}) (string, error) {
	in, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	out := argString(a, "output")
	if out == "" {
		return "", errors.New("output 不能为空")
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	raw, err := readTextFile(in, argString(a, "encoding"))
	if err != nil {
		return "", err
	}
	to := strings.ToLower(argString(a, "to"))
	if to == "" {
		switch strings.ToLower(filepath.Ext(absOut)) {
		case ".json":
			to = "json"
		case ".tsv":
			to = "tsv"
		default:
			to = "csv"
		}
	}
	var outBytes []byte
	switch to {
	case "json":
		rows, err := parseCSV(raw, delimArg(a, "delimiter", ','))
		if err != nil {
			return "", err
		}
		hasHeader := argBoolDef(a, "header", true)
		var arr []interface{}
		if hasHeader && len(rows) > 0 {
			header := uniqueHeaders(rows[0])
			for _, r := range rows[1:] {
				obj := map[string]interface{}{}
				for i, h := range header {
					v := ""
					if i < len(r) {
						v = r[i]
					}
					obj[h] = v
				}
				arr = append(arr, obj)
			}
		} else {
			for _, r := range rows {
				arr = append(arr, r)
			}
		}
		outBytes, err = json.MarshalIndent(arr, "", "  ")
		if err != nil {
			return "", err
		}
	case "csv", "tsv":
		delim := delimArg(a, "out_delimiter", ',')
		if to == "tsv" {
			delim = '\t'
		}
		rows, err := jsonRowsToTable(raw)
		if err != nil {
			return "", err
		}
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		w.Comma = delim
		for _, r := range rows {
			if err := w.Write(r); err != nil {
				return "", err
			}
		}
		w.Flush()
		if err := w.Error(); err != nil {
			return "", err
		}
		outBytes = buf.Bytes()
	default:
		return "", fmt.Errorf("不支持的 to：%s（json / csv / tsv）", to)
	}
	if strings.ToLower(argString(a, "output_encoding")) == "gbk" {
		enc, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), outBytes)
		if err != nil {
			return "", fmt.Errorf("输出 GBK 失败：%v", err)
		}
		outBytes = enc
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(absOut, outBytes, 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("已转换 → %s（%s，%d B）", absOut, to, len(outBytes)), nil
}

func csvClean(a map[string]interface{}) (string, error) {
	in, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	out := argString(a, "output")
	if out == "" {
		return "", errors.New("output 不能为空")
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(in, absOut) {
		return "", errors.New("输出文件不能覆盖输入文件")
	}
	raw, err := readTextFile(in, argString(a, "encoding"))
	if err != nil {
		return "", err
	}
	delim := delimArg(a, "delimiter", ',')
	rows, err := parseCSV(raw, delim)
	if err != nil {
		return "", err
	}
	doTrim := argBoolDef(a, "trim", true)
	dropEmpty := argBoolDef(a, "drop_empty", true)
	dedupe := argBoolDef(a, "dedupe", true)
	var cleaned [][]string
	seen := map[string]bool{}
	dropped, dup := 0, 0
	for _, r := range rows {
		if doTrim {
			for i := range r {
				r[i] = strings.TrimSpace(r[i])
			}
		}
		if dropEmpty {
			all := true
			for _, v := range r {
				if v != "" {
					all = false
					break
				}
			}
			if all {
				dropped++
				continue
			}
		}
		if dedupe {
			key, _ := json.Marshal(r)
			if seen[string(key)] {
				dup++
				continue
			}
			seen[string(key)] = true
		}
		cleaned = append(cleaned, r)
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Comma = delim
	for _, r := range cleaned {
		if err := w.Write(r); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	outBytes := buf.Bytes()
	if strings.ToLower(argString(a, "output_encoding")) == "gbk" {
		enc, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), outBytes)
		if err != nil {
			return "", fmt.Errorf("输出 GBK 失败：%v", err)
		}
		outBytes = enc
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(absOut, outBytes, 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("已清洗 → %s：保留 %d 行，去重 %d，删除空行 %d", absOut, len(cleaned), dup, dropped), nil
}

// ── CSV / JSON ──

func parseCSV(raw []byte, delim rune) ([][]string, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	r := csv.NewReader(bytes.NewReader(raw))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var rows [][]string
	for {
		rec, err := r.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("CSV 解析失败（第 %d 行）：%v", len(rows)+1, err)
		}
		rows = append(rows, rec)
		if len(rows) > maxRows {
			return nil, fmt.Errorf("行数超过上限 %d", maxRows)
		}
	}
	return rows, nil
}

// jsonRowsToTable 把 JSON（对象数组 / 二维数组）转成表格行。
func jsonRowsToTable(raw []byte) ([][]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("JSON 解析失败：%v", err)
	}
	arr, ok := v.([]interface{})
	if !ok {
		return nil, errors.New("JSON 输入必须是数组")
	}
	if len(arr) == 0 {
		return nil, nil
	}
	if obj, ok := arr[0].(map[string]interface{}); ok {
		var header []string
		seen := map[string]bool{}
		for _, item := range arr {
			m, _ := item.(map[string]interface{})
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if !seen[k] {
					seen[k] = true
					header = append(header, k)
				}
			}
		}
		if len(header) == 0 {
			for k := range obj {
				header = append(header, k)
			}
		}
		rows := [][]string{header}
		for _, item := range arr {
			m, _ := item.(map[string]interface{})
			row := make([]string, len(header))
			for i, h := range header {
				row[i] = jsonCell(m[h])
			}
			rows = append(rows, row)
		}
		return rows, nil
	}
	var rows [][]string
	for _, item := range arr {
		sub, ok := item.([]interface{})
		if !ok {
			return nil, errors.New("数组元素类型不一致（需全为对象或全为数组）")
		}
		row := make([]string, len(sub))
		for i, x := range sub {
			row[i] = jsonCell(x)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func jsonCell(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func uniqueHeaders(header []string) []string {
	out := make([]string, len(header))
	seen := map[string]bool{}
	for i, h := range header {
		h = strings.TrimSpace(h)
		if h == "" {
			h = fmt.Sprintf("col_%d", i+1)
		}
		if seen[h] {
			h = fmt.Sprintf("%s_%d", h, i+1)
		}
		seen[h] = true
		out[i] = h
	}
	return out
}

// ── 文件与参数 ──

func readTextFile(path, enc string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("文件不存在：%s", path)
	}
	if st.Size() > maxCSV {
		return nil, fmt.Errorf("文件超过 %d MB", maxCSV>>20)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "", "auto":
		if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
			return bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}), nil
		}
		if !utf8.Valid(raw) {
			if out, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), raw); err == nil {
				return out, nil
			}
		}
		return raw, nil
	case "utf-8", "utf8":
		return bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}), nil
	case "gbk":
		out, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), raw)
		if err != nil {
			return nil, fmt.Errorf("GBK 解码失败：%v", err)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("不支持的编码：%s", enc)
	}
}

func absFile(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("路径不能为空")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

func delimArg(a map[string]interface{}, key string, def rune) rune {
	s := argString(a, key)
	if s == "" {
		return def
	}
	r := []rune(s)
	if len(r) != 1 {
		return def
	}
	return r[0]
}

func argString(a map[string]interface{}, key string) string {
	v, _ := a[key].(string)
	return strings.TrimSpace(v)
}

func argBoolDef(a map[string]interface{}, key string, def bool) bool {
	v, ok := a[key].(bool)
	if !ok {
		return def
	}
	return v
}

func trimNum(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	return s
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
