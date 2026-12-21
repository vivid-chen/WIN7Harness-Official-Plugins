// Command hash-verify 是一个 MCP stdio 插件：生成与校验 SHA256 清单。
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	pluginName = "hash-verify"
	maxFiles   = 200000
	maxLines   = 2000 // 结果里最多回显的清单行数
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
			"name":        "hash_make",
			"description": "为文件/目录生成 SHA256 清单（sha256sum 兼容格式）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"paths":  map[string]interface{}{"type": "array", "items": str, "description": "文件或目录列表（目录会递归）"},
					"output": map[string]string{"type": "string", "description": "清单输出文件；留空则直接返回文本"},
				},
				"required": []string{"paths"},
			},
		},
		{
			"name":        "hash_check",
			"description": "按 SHA256 清单校验文件，报告通过 / 不匹配 / 缺失。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"manifest": str,
					"base_dir": map[string]string{"type": "string", "description": "相对路径基准目录，默认清单所在目录"},
				},
				"required": []string{"manifest"},
			},
		},
		{
			"name":        "hash_file",
			"description": "计算单个文件的 SHA256 与大小。",
			"inputSchema": map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"path": str},
				"required":   []string{"path"},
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
	case "hash_make":
		out, err = hashMake(params.Arguments)
	case "hash_check":
		out, err = hashCheck(params.Arguments)
	case "hash_file":
		out, err = hashFile(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

type manifestEntry struct {
	Hash string
	Path string
}

func hashMake(a map[string]interface{}) (string, error) {
	roots := argStrings(a, "paths")
	if len(roots) == 0 {
		return "", errors.New("paths 不能为空")
	}
	outPath := strings.TrimSpace(argString(a, "output"))
	absOut := ""
	if outPath != "" {
		p, err := filepath.Abs(outPath)
		if err != nil {
			return "", err
		}
		absOut = filepath.Clean(p)
	}
	var entries []manifestEntry
	var totalBytes int64
	for _, root := range roots {
		abs, err := filepath.Abs(strings.TrimSpace(root))
		if err != nil {
			return "", err
		}
		abs = filepath.Clean(abs)
		if _, err := os.Stat(abs); err != nil {
			return "", fmt.Errorf("路径不存在：%s", abs)
		}
		// 清单条目统一相对输入的父目录，这样在清单所在目录直接校验即可。
		base := filepath.Dir(abs)
		err = filepath.WalkDir(abs, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !d.Type().IsRegular() {
				return nil
			}
			if absOut != "" && strings.EqualFold(filepath.Clean(path), absOut) {
				return nil
			}
			if len(entries) >= maxFiles {
				return fmt.Errorf("文件数超过上限 %d", maxFiles)
			}
			sum, size, err := hashOneFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(base, path)
			if err != nil || strings.HasPrefix(rel, "..") {
				rel = path // 跨盘符等情况退回绝对路径
			}
			totalBytes += size
			entries = append(entries, manifestEntry{Hash: sum, Path: filepath.ToSlash(rel)})
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	if len(entries) == 0 {
		return "", errors.New("没有找到可哈希的普通文件")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.Hash + "  " + e.Path + "\n")
	}
	manifest := b.String()
	if absOut != "" {
		if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(absOut, []byte(manifest), 0o644); err != nil {
			return "", err
		}
		return fmt.Sprintf("已写入清单：%s\n共 %d 个文件，合计 %s", absOut, len(entries), humanSize(totalBytes)), nil
	}
	lines := strings.Split(strings.TrimRight(manifest, "\n"), "\n")
	note := ""
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		note = fmt.Sprintf("\n… 还有 %d 行未显示，建议用 output 参数写入文件。", len(entries)-maxLines)
	}
	return fmt.Sprintf("共 %d 个文件，合计 %s\n%s%s", len(entries), humanSize(totalBytes), strings.Join(lines, "\n"), note), nil
}

func hashCheck(a map[string]interface{}) (string, error) {
	manifestPath := strings.TrimSpace(argString(a, "manifest"))
	if manifestPath == "" {
		return "", errors.New("manifest 不能为空")
	}
	abs, err := filepath.Abs(manifestPath)
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("读取清单失败：%s", err)
	}
	base := strings.TrimSpace(argString(a, "base_dir"))
	if base == "" {
		base = filepath.Dir(abs)
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	var okN, badN, missingN, skipN int
	var problems []string
	seen := 0
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		e, err := parseManifestLine(line)
		if err != nil {
			skipN++
			continue
		}
		seen++
		full := filepath.FromSlash(e.Path)
		if !filepath.IsAbs(full) {
			full = filepath.Join(absBase, full)
		}
		st, statErr := os.Stat(full)
		if statErr != nil || !st.Mode().IsRegular() {
			missingN++
			if len(problems) < 20 {
				problems = append(problems, "缺失："+e.Path)
			}
			continue
		}
		sum, _, err := hashOneFile(full)
		if err != nil {
			badN++
			if len(problems) < 20 {
				problems = append(problems, "读取失败："+e.Path+"（"+err.Error()+"）")
			}
			continue
		}
		if !strings.EqualFold(sum, e.Hash) {
			badN++
			if len(problems) < 20 {
				problems = append(problems, "不匹配："+e.Path)
			}
			continue
		}
		okN++
	}
	if seen == 0 {
		return "", errors.New("清单里没有可解析的条目（期望 “<sha256>  <路径>”）")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "校验完成：通过 %d，不匹配/失败 %d，缺失 %d，无法解析 %d", okN, badN, missingN, skipN)
	if badN+missingN > 0 {
		b.WriteString("\n" + strings.Join(problems, "\n"))
		if badN+missingN > len(problems) {
			fmt.Fprintf(&b, "\n… 共 %d 处问题", badN+missingN)
		}
	}
	return b.String(), nil
}

func hashFile(a map[string]interface{}) (string, error) {
	p := strings.TrimSpace(argString(a, "path"))
	if p == "" {
		return "", errors.New("path 不能为空")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("不是普通文件：%s", abs)
	}
	sum, size, err := hashOneFile(abs)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s\n%s\n%d 字节", sum, abs, size), nil
}

// ── 哈希 ──

func hashOneFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func parseManifestLine(line string) (manifestEntry, error) {
	line = strings.TrimSpace(line)
	// sha256sum 格式：<hex>  <path> 或 <hex> *<path>（二进制模式）
	idx := strings.IndexAny(line, " \t")
	if idx <= 0 {
		return manifestEntry{}, errors.New("bad line")
	}
	sum := strings.ToLower(line[:idx])
	rest := strings.TrimLeft(line[idx:], " \t")
	rest = strings.TrimPrefix(rest, "*")
	if len(sum) != 64 || rest == "" {
		return manifestEntry{}, errors.New("bad line")
	}
	for _, r := range sum {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return manifestEntry{}, errors.New("bad hash")
		}
	}
	return manifestEntry{Hash: sum, Path: rest}, nil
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

func argStrings(a map[string]interface{}, key string) []string {
	list, _ := a[key].([]interface{})
	out := make([]string, 0, len(list))
	for _, v := range list {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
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
