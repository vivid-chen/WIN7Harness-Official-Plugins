// Command pdf-tools 是一个 MCP stdio 插件：提供 PDF 合并 / 拆分 / 压缩 / 信息读取。
// 纯 Go 实现（pdfcpu），不依赖外部运行时，Win7 上可直接运行。
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	pdflog "github.com/pdfcpu/pdfcpu/pkg/log"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

const (
	pluginName    = "pdf-tools"
	pluginVersion = "0.1.0"
	maxInputBytes = 256 << 20 // 单个输入 PDF 上限 256MB
	maxMergeFiles = 64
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
	// pdfcpu 的 CLI logger 默认写 stdout，会污染 MCP 协议流；统一改到 stderr。
	pdflog.SetCLILogger(log.New(os.Stderr, "", 0))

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
			"serverInfo":      map[string]string{"name": pluginName, "version": pluginVersion},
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
			"name":        "pdf_info",
			"description": "读取 PDF 的基本信息（页数、版本、标题、作者、生产者）。",
			"inputSchema": map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"path": str},
				"required":   []string{"path"},
			},
		},
		{
			"name":        "pdf_merge",
			"description": "把多个 PDF 按顺序合并成一个文件。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"inputs":  map[string]interface{}{"type": "array", "items": str, "description": "按顺序合并的 PDF 路径列表"},
					"output":  str,
					"divider": map[string]string{"type": "boolean", "description": "是否在每份文档之间插入分页"},
				},
				"required": []string{"inputs", "output"},
			},
		},
		{
			"name":        "pdf_split",
			"description": "拆分 PDF：按页范围（如 1-3,5）抽取，或每 N 页拆一份。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":      str,
					"pages":      map[string]string{"type": "string", "description": "页范围，如 1-3,5；留空则按 span 拆分"},
					"span":       map[string]string{"type": "integer", "description": "每份页数，默认 1"},
					"output_dir": map[string]string{"type": "string", "description": "输出目录，默认与输入同目录"},
				},
				"required": []string{"input"},
			},
		},
		{
			"name":        "pdf_compress",
			"description": "优化 / 压缩 PDF 体积（重写对象流、去冗余），输出到新文件。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":          str,
					"output":         str,
					"validate_first": map[string]string{"type": "boolean", "description": "压缩前先校验 PDF 结构"},
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "pdf_rotate",
			"description": "旋转页面（90 / 180 / 270 度），输出到新文件。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":    str,
					"output":   str,
					"rotation": map[string]string{"type": "integer", "description": "旋转角度：90 / 180 / 270，默认 90"},
					"pages":    map[string]string{"type": "string", "description": "页范围，如 1-3,5；留空为全部页"},
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "pdf_extract_images",
			"description": "把 PDF 里的图片导出到目录。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":      str,
					"output_dir": map[string]string{"type": "string", "description": "输出目录，默认与输入同目录下的 images"},
					"pages":      map[string]string{"type": "string", "description": "页范围，如 1-3,5；留空为全部页"},
				},
				"required": []string{"input"},
			},
		},
		{
			"name":        "pdf_encrypt",
			"description": "用密码加密 PDF（AES-256）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":          str,
					"output":         str,
					"user_password":  map[string]string{"type": "string", "description": "打开文档需要的密码"},
					"owner_password": map[string]string{"type": "string", "description": "权限密码，可留空"},
					"aes":            map[string]string{"type": "boolean", "description": "是否使用 AES，默认 true"},
				},
				"required": []string{"input", "output", "user_password"},
			},
		},
		{
			"name":        "pdf_decrypt",
			"description": "解密 PDF，输出无密码版本。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":    str,
					"output":   str,
					"password": map[string]string{"type": "string", "description": "用户密码，无密码文档可留空"},
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "pdf_pages",
			"description": "删除页面或按新顺序重排页面。order 优先于 remove。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":  str,
					"output": str,
					"remove": map[string]string{"type": "string", "description": "要删除的页范围，如 1-3,5"},
					"order":  map[string]string{"type": "string", "description": "新的页顺序，如 3,1,2 或 2-4,1"},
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
	// 损坏的 PDF 可能让底层库 panic：兜住，返回错误而不是让插件进程退出。
	defer func() {
		if r := recover(); r != nil {
			resp = toolError(req, fmt.Sprintf("处理 %s 时发生内部错误：%v", params.Name, r))
		}
	}()
	var out string
	var err error
	switch params.Name {
	case "pdf_info":
		out, err = pdfInfo(params.Arguments)
	case "pdf_merge":
		out, err = pdfMerge(params.Arguments)
	case "pdf_split":
		out, err = pdfSplit(params.Arguments)
	case "pdf_compress":
		out, err = pdfCompress(params.Arguments)
	case "pdf_rotate":
		out, err = pdfRotate(params.Arguments)
	case "pdf_extract_images":
		out, err = pdfExtractImages(params.Arguments)
	case "pdf_encrypt":
		out, err = pdfEncrypt(params.Arguments)
	case "pdf_decrypt":
		out, err = pdfDecrypt(params.Arguments)
	case "pdf_pages":
		out, err = pdfPages(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

func pdfInfo(a map[string]interface{}) (string, error) {
	path, err := absPDF(argString(a, "path"), true)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := api.PDFInfo(f, filepath.Base(path), nil, model.NewDefaultConfiguration())
	if err != nil {
		return "", fmt.Errorf("读取 PDF 失败（加密文档需要先解密）：%v", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "文件：%s\n页数：%d\n版本：%s\n", path, info.PageCount, info.Version)
	if info.Title != "" {
		fmt.Fprintf(&b, "标题：%s\n", info.Title)
	}
	if info.Author != "" {
		fmt.Fprintf(&b, "作者：%s\n", info.Author)
	}
	if info.Producer != "" {
		fmt.Fprintf(&b, "生产者：%s\n", info.Producer)
	}
	st, _ := os.Stat(path)
	fmt.Fprintf(&b, "大小：%s", humanSize(st.Size()))
	return strings.TrimRight(b.String(), "\n"), nil
}

func pdfMerge(a map[string]interface{}) (string, error) {
	inputs := argStrings(a, "inputs")
	if len(inputs) < 2 {
		return "", errors.New("至少需要 2 个输入 PDF")
	}
	if len(inputs) > maxMergeFiles {
		return "", fmt.Errorf("一次最多合并 %d 个 PDF", maxMergeFiles)
	}
	abs := make([]string, 0, len(inputs))
	for _, in := range inputs {
		p, err := absPDF(in, true)
		if err != nil {
			return "", err
		}
		abs = append(abs, p)
	}
	out, err := absPDF(argString(a, "output"), false)
	if err != nil {
		return "", err
	}
	for _, in := range abs {
		if strings.EqualFold(in, out) {
			return "", errors.New("输出文件不能覆盖输入文件")
		}
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", err
	}
	if err := api.MergeCreateFile(abs, out, argBool(a, "divider"), model.NewDefaultConfiguration()); err != nil {
		return "", fmt.Errorf("合并失败：%v", err)
	}
	st, _ := os.Stat(out)
	return fmt.Sprintf("已合并 %d 个 PDF → %s（%s）", len(abs), out, humanSize(st.Size())), nil
}

func pdfSplit(a map[string]interface{}) (string, error) {
	in, err := absPDF(argString(a, "input"), true)
	if err != nil {
		return "", err
	}
	outDir := strings.TrimSpace(argString(a, "output_dir"))
	if outDir == "" {
		outDir = filepath.Dir(in)
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return "", err
	}
	if pages := argString(a, "pages"); pages != "" {
		sel := splitPageSelection(pages)
		if len(sel) == 0 {
			return "", errors.New("页范围格式不对，例如 1-3,5")
		}
		if err := api.ExtractPagesFile(in, absOut, sel, model.NewDefaultConfiguration()); err != nil {
			return "", fmt.Errorf("按页拆分失败：%v", err)
		}
		return fmt.Sprintf("已按页码 %s 拆分 → %s", pages, absOut), nil
	}
	span := argInt(a, "span", 1)
	if span < 1 {
		span = 1
	}
	if err := api.SplitFile(in, absOut, span, model.NewDefaultConfiguration()); err != nil {
		return "", fmt.Errorf("拆分失败：%v", err)
	}
	return fmt.Sprintf("已每 %d 页拆分 → %s", span, absOut), nil
}

func pdfCompress(a map[string]interface{}) (string, error) {
	in, err := absPDF(argString(a, "input"), true)
	if err != nil {
		return "", err
	}
	out, err := absPDF(argString(a, "output"), false)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(in, out) {
		return "", errors.New("输出文件不能覆盖输入文件")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", err
	}
	conf := model.NewDefaultConfiguration()
	if argBool(a, "validate_first") {
		if err := api.ValidateFile(in, conf); err != nil {
			return "", fmt.Errorf("PDF 校验失败：%v", err)
		}
	}
	if err := api.OptimizeFile(in, out, conf); err != nil {
		return "", fmt.Errorf("压缩失败：%v", err)
	}
	before, _ := os.Stat(in)
	after, _ := os.Stat(out)
	return fmt.Sprintf("已压缩 → %s（%s → %s）", out, humanSize(before.Size()), humanSize(after.Size())), nil
}

// inOutPDF 解析输入/输出路径：输入必须存在，输出不得覆盖输入，并自动建输出目录。
func inOutPDF(a map[string]interface{}) (string, string, error) {
	in, err := absPDF(argString(a, "input"), true)
	if err != nil {
		return "", "", err
	}
	out, err := absPDF(argString(a, "output"), false)
	if err != nil {
		return "", "", err
	}
	if strings.EqualFold(in, out) {
		return "", "", errors.New("输出文件不能覆盖输入文件")
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return "", "", err
	}
	return in, out, nil
}

func pdfRotate(a map[string]interface{}) (string, error) {
	in, out, err := inOutPDF(a)
	if err != nil {
		return "", err
	}
	rot := argInt(a, "rotation", 90)
	if rot%90 != 0 || rot == 0 {
		return "", errors.New("rotation 必须是 90 的倍数（如 90 / 180 / 270）")
	}
	var sel []string
	if pages := argString(a, "pages"); pages != "" {
		sel = splitPageSelection(pages)
	}
	if err := api.RotateFile(in, out, rot, sel, model.NewDefaultConfiguration()); err != nil {
		return "", fmt.Errorf("旋转失败：%v", err)
	}
	return fmt.Sprintf("已旋转 %d° → %s", rot, out), nil
}

func pdfExtractImages(a map[string]interface{}) (string, error) {
	in, err := absPDF(argString(a, "input"), true)
	if err != nil {
		return "", err
	}
	outDir := strings.TrimSpace(argString(a, "output_dir"))
	if outDir == "" {
		outDir = filepath.Join(filepath.Dir(in), "images")
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return "", err
	}
	var sel []string
	if pages := argString(a, "pages"); pages != "" {
		sel = splitPageSelection(pages)
	}
	if err := api.ExtractImagesFile(in, absOut, sel, model.NewDefaultConfiguration()); err != nil {
		return "", fmt.Errorf("导出图片失败（文档里可能没有图片）：%v", err)
	}
	return "已导出图片 → " + absOut, nil
}

func pdfEncrypt(a map[string]interface{}) (string, error) {
	in, out, err := inOutPDF(a)
	if err != nil {
		return "", err
	}
	upw := argString(a, "user_password")
	if upw == "" {
		return "", errors.New("user_password 不能为空")
	}
	conf := model.NewDefaultConfiguration()
	conf.UserPW = upw
	conf.OwnerPW = argString(a, "owner_password")
	if conf.OwnerPW == "" {
		// pdfcpu 要求 owner 密码；未提供时与用户密码一致（权限为全部允许）。
		conf.OwnerPW = upw
	}
	conf.EncryptUsingAES = argBoolDef(a, "aes", true)
	conf.EncryptKeyLength = 256
	conf.Permissions = model.PermissionsAll
	if err := api.EncryptFile(in, out, conf); err != nil {
		return "", fmt.Errorf("加密失败：%v", err)
	}
	return "已加密 → " + out + "（打开时需要用户密码）", nil
}

func pdfDecrypt(a map[string]interface{}) (string, error) {
	in, out, err := inOutPDF(a)
	if err != nil {
		return "", err
	}
	conf := model.NewDefaultConfiguration()
	conf.UserPW = argString(a, "password")
	if err := api.DecryptFile(in, out, conf); err != nil {
		return "", fmt.Errorf("解密失败（密码不对或文档未加密？）：%v", err)
	}
	return "已解密 → " + out, nil
}

func pdfPages(a map[string]interface{}) (string, error) {
	in, out, err := inOutPDF(a)
	if err != nil {
		return "", err
	}
	conf := model.NewDefaultConfiguration()
	if order := argString(a, "order"); order != "" {
		if err := api.CollectFile(in, out, splitPageSelection(order), conf); err != nil {
			return "", fmt.Errorf("重排失败：%v", err)
		}
		return fmt.Sprintf("已按 %s 重排 → %s", order, out), nil
	}
	if remove := argString(a, "remove"); remove != "" {
		if err := api.RemovePagesFile(in, out, splitPageSelection(remove), conf); err != nil {
			return "", fmt.Errorf("删除页面失败：%v", err)
		}
		return fmt.Sprintf("已删除页 %s → %s", remove, out), nil
	}
	return "", errors.New("order 或 remove 至少填一个")
}

func splitPageSelection(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ── 路径与参数 ──

// absPDF 规范化路径并限制为 .pdf；mustExist 时还会检查普通文件与大小上限。
func absPDF(raw string, mustExist bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("PDF 路径不能为空")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if !strings.EqualFold(filepath.Ext(abs), ".pdf") {
		return "", fmt.Errorf("只接受 .pdf 文件：%s", abs)
	}
	if mustExist {
		st, err := os.Stat(abs)
		if err != nil {
			return "", fmt.Errorf("文件不存在：%s", abs)
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("不是普通文件：%s", abs)
		}
		if st.Size() > maxInputBytes {
			return "", fmt.Errorf("文件超过 %d MB：%s", maxInputBytes>>20, abs)
		}
	}
	return abs, nil
}

func argString(a map[string]interface{}, key string) string {
	v, _ := a[key].(string)
	return strings.TrimSpace(v)
}

func argBool(a map[string]interface{}, key string) bool {
	v, _ := a[key].(bool)
	return v
}

func argBoolDef(a map[string]interface{}, key string, def bool) bool {
	v, ok := a[key].(bool)
	if !ok {
		return def
	}
	return v
}

func argInt(a map[string]interface{}, key string, def int) int {
	switch v := a[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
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

// ── JSON-RPC 回应 ──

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
