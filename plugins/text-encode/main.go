// Command text-encode 是一个 MCP stdio 插件：检测与转换文本编码（UTF-8 / GBK / GB18030 / UTF-16）和换行符。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

const (
	pluginName   = "text-encode"
	maxTextBytes = 32 << 20 // 32MB
)

var bomUTF8 = []byte{0xEF, 0xBB, 0xBF}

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
			"name":        "text_inspect",
			"description": "检测文本文件的编码、BOM、换行符并给出预览。",
			"inputSchema": map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"path": str},
				"required":   []string{"path"},
			},
		},
		{
			"name":        "text_convert",
			"description": "转换文本文件编码（UTF-8 / GBK / GB18030 / UTF-16LE / UTF-16BE），可统一换行符与 BOM。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":  str,
					"output": str,
					"from":   map[string]string{"type": "string", "description": "源编码：auto（默认）/ utf-8 / gbk / gb18030 / utf-16le / utf-16be"},
					"to":     map[string]string{"type": "string", "description": "目标编码：utf-8（默认）/ gbk / gb18030 / utf-16le / utf-16be"},
					"eol":    map[string]string{"type": "string", "description": "换行：keep（默认）/ crlf / lf"},
					"bom":    map[string]string{"type": "string", "description": "BOM：keep（默认）/ add / remove"},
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
	case "text_inspect":
		out, err = textInspect(params.Arguments)
	case "text_convert":
		out, err = textConvert(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

func textInspect(a map[string]interface{}) (string, error) {
	path, err := absTextFile(argString(a, "path"), true)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	enc := detectEncoding(raw)
	crlf := bytes.Count(raw, []byte("\r\n"))
	lf := bytes.Count(raw, []byte("\n")) - crlf
	cr := bytes.Count(raw, []byte("\r")) - crlf
	decoded, _, derr := decodeToUTF8(raw, enc)
	preview := ""
	if derr == nil {
		runes := []rune(string(decoded))
		if len(runes) > 160 {
			preview = string(runes[:160]) + "…"
		} else {
			preview = string(runes)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "文件：%s\n大小：%d B\n编码：%s%s\n换行：CRLF %d / LF %d / CR %d\n", path, len(raw), enc, bomLabel(raw), crlf, lf, cr)
	if derr != nil {
		fmt.Fprintf(&b, "解码预览失败：%v", derr)
	} else {
		fmt.Fprintf(&b, "预览：\n%s", preview)
	}
	return b.String(), nil
}

func textConvert(a map[string]interface{}) (string, error) {
	in, err := absTextFile(argString(a, "input"), true)
	if err != nil {
		return "", err
	}
	out, err := absTextFile(argString(a, "output"), false)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(in, out) {
		return "", errors.New("输出文件不能覆盖输入文件")
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		return "", err
	}
	decoded, from, err := decodeToUTF8(raw, argString(a, "from"))
	if err != nil {
		return "", fmt.Errorf("按 %s 解码失败：%v", from, err)
	}
	to := argString(a, "to")
	if to == "" {
		to = "utf-8"
	}
	decoded = normalizeEOL(decoded, argString(a, "eol"))
	bom := hasBOM(raw)
	switch strings.ToLower(argString(a, "bom")) {
	case "add":
		bom = true
	case "remove":
		bom = false
	}
	encoded, err := encodeFromUTF8(decoded, to, bom)
	if err != nil {
		return "", fmt.Errorf("编码为 %s 失败（目标编码可能不支持这些字符）：%v", to, err)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(out, encoded, 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("已转换：%s（%s）→ %s（%s，%d B）", in, from, out, to, len(encoded)), nil
}

// ── 编解码 ──

func detectEncoding(raw []byte) string {
	switch {
	case bytes.HasPrefix(raw, bomUTF8):
		return "utf-8"
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		return "utf-16le"
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		return "utf-16be"
	}
	if utf8.Valid(raw) {
		return "utf-8"
	}
	if _, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), raw); err == nil {
		return "gbk"
	}
	return "gb18030"
}

func decodeToUTF8(raw []byte, from string) ([]byte, string, error) {
	from = strings.ToLower(strings.TrimSpace(from))
	if from == "" || from == "auto" {
		from = detectEncoding(raw)
	}
	var dec *encoding.Decoder
	switch from {
	case "utf-8", "utf8":
		raw = bytes.TrimPrefix(raw, bomUTF8)
		if !utf8.Valid(raw) {
			return nil, "utf-8", errors.New("内容不是合法 UTF-8，可用 from=gbk 重试")
		}
		return raw, "utf-8", nil
	case "utf-16", "utf16", "utf-16le", "utf16le":
		dec = unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewDecoder()
		from = "utf-16le"
	case "utf-16be", "utf16be":
		dec = unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewDecoder()
		from = "utf-16be"
	case "gbk":
		dec = simplifiedchinese.GBK.NewDecoder()
	case "gb18030":
		dec = simplifiedchinese.GB18030.NewDecoder()
	default:
		return nil, from, fmt.Errorf("不支持的源编码：%s", from)
	}
	// UTF-16 带 BOM 时先去掉，避免解码出 U+FEFF。
	if from == "utf-16le" {
		raw = bytes.TrimPrefix(raw, []byte{0xFF, 0xFE})
	} else if from == "utf-16be" {
		raw = bytes.TrimPrefix(raw, []byte{0xFE, 0xFF})
	}
	out, _, err := transform.Bytes(dec, raw)
	if err != nil {
		return nil, from, err
	}
	return out, from, nil
}

func encodeFromUTF8(utf8Bytes []byte, to string, bom bool) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(to)) {
	case "utf-8", "utf8":
		if bom {
			return append(append([]byte{}, bomUTF8...), utf8Bytes...), nil
		}
		return utf8Bytes, nil
	case "gbk":
		out, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), utf8Bytes)
		return out, err
	case "gb18030":
		out, _, err := transform.Bytes(simplifiedchinese.GB18030.NewEncoder(), utf8Bytes)
		return out, err
	case "utf-16", "utf16", "utf-16le", "utf16le":
		enc := unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM).NewEncoder()
		if bom {
			enc = unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder()
		}
		out, _, err := transform.Bytes(enc, utf8Bytes)
		return out, err
	case "utf-16be", "utf16be":
		enc := unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM).NewEncoder()
		if bom {
			enc = unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder()
		}
		out, _, err := transform.Bytes(enc, utf8Bytes)
		return out, err
	}
	return nil, fmt.Errorf("不支持的目标编码：%s", to)
}

func normalizeEOL(b []byte, eol string) []byte {
	switch strings.ToLower(strings.TrimSpace(eol)) {
	case "crlf":
		return bytes.ReplaceAll(toLF(b), []byte("\n"), []byte("\r\n"))
	case "lf":
		return toLF(b)
	default:
		return b
	}
}

func toLF(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))
}

func hasBOM(raw []byte) bool {
	return bytes.HasPrefix(raw, bomUTF8) || bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) || bytes.HasPrefix(raw, []byte{0xFE, 0xFF})
}

func bomLabel(raw []byte) string {
	switch {
	case bytes.HasPrefix(raw, bomUTF8):
		return "（UTF-8 BOM）"
	case bytes.HasPrefix(raw, []byte{0xFF, 0xFE}):
		return "（UTF-16LE BOM）"
	case bytes.HasPrefix(raw, []byte{0xFE, 0xFF}):
		return "（UTF-16BE BOM）"
	}
	return ""
}

// ── 路径与参数 ──

func absTextFile(raw string, mustExist bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("文件路径不能为空")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if mustExist {
		st, err := os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("文件不存在：%s", abs)
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("不是普通文件：%s", abs)
		}
		if st.Size() > maxTextBytes {
			return "", fmt.Errorf("文件超过 %d MB：%s", maxTextBytes>>20, abs)
		}
	}
	return abs, nil
}

func argString(a map[string]interface{}, key string) string {
	v, _ := a[key].(string)
	return strings.TrimSpace(v)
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
