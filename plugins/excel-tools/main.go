// Command excel-tools 是一个 MCP stdio 插件：Excel（.xlsx/.xlsm）读取、写入、转换与排版。
package main

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

const (
	pluginName   = "excel-tools"
	maxFileBytes = 64 << 20
	maxReadCells = 100000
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
	strDesc := func(desc string) map[string]string {
		return map[string]string{"type": "string", "description": desc}
	}
	boolDesc := func(desc string) map[string]string {
		return map[string]string{"type": "boolean", "description": desc}
	}
	return []map[string]interface{}{
		{
			"name":        "xlsx_info",
			"description": "查看 Excel 工作簿：工作表列表、每个工作表的已用区域（行列数），以及前 5 行 × 8 列预览。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input": str,
				},
				"required": []string{"input"},
			},
		},
		{
			"name":        "xlsx_read",
			"description": "读取 Excel 工作表区域，输出 Markdown 表格或 JSON 对象数组（单次上限 10 万单元格）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":  str,
					"sheet":  strDesc("工作表名，默认第一个工作表"),
					"range":  strDesc("单元格区域（如 A1:C20），默认已用区域"),
					"header": boolDesc("是否把区域首行作为表头（默认 true）"),
					"format": strDesc("输出格式：markdown（默认）/ json"),
				},
				"required": []string{"input"},
			},
		},
		{
			"name":        "xlsx_write",
			"description": "向 Excel 写入数据（文件不存在则新建工作簿）；字符串以 = 开头按公式写入，支持 overwrite / append 模式。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input": str,
					"data": map[string]interface{}{
						"description": "JSON 数据：对象数组或二维数组（也可传入 JSON 字符串）",
						"type":        []string{"array", "string"},
					},
					"sheet": strDesc("目标工作表名，默认第一个工作表；不存在则创建"),
					"mode":  strDesc("写入模式：overwrite（默认，从 start 覆盖写入）/ append（追加到已有数据末尾）"),
					"start": strDesc("起始单元格（如 B2），默认 A1；append 且未指定时接在已有数据末尾之后"),
				},
				"required": []string{"input", "data"},
			},
		},
		{
			"name":        "xlsx_convert",
			"description": "把 Excel 工作表区域转换为 CSV / TSV / JSON（支持 GBK 输出，输出文件不能覆盖输入文件）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":           str,
					"output":          str,
					"sheet":           strDesc("工作表名，默认第一个工作表"),
					"range":           strDesc("单元格区域（如 A1:C20），默认已用区域"),
					"header":          boolDesc("是否把区域首行作为表头（默认 true，影响 JSON 对象键）"),
					"to":              strDesc("输出格式：csv / tsv / json，默认按输出扩展名判断"),
					"output_encoding": strDesc("输出编码：utf-8（默认）/ gbk"),
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "xlsx_style",
			"description": "排版 Excel 工作表：表头加粗+浅灰底、列宽、冻结首行、整列数字格式。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":         str,
					"sheet":         strDesc("工作表名，默认第一个工作表"),
					"header_row":    map[string]string{"type": "integer", "description": "表头行号，默认 1（设为 0 跳过表头样式）"},
					"col_widths":    map[string]interface{}{"type": []string{"number", "object"}, "description": "列宽：对象（如 {\"A\":20,\"B:D\":12}）或数字（统一列宽）"},
					"freeze_header": boolDesc("是否冻结首行（默认 true）"),
					"number_format": map[string]interface{}{"type": "object", "description": "整列数字格式对象（如 {\"C\":\"0.00\"}，列可为 C 或 C:D）"},
				},
				"required": []string{"input"},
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
	case "xlsx_info":
		out, err = xlsxInfo(params.Arguments)
	case "xlsx_read":
		out, err = xlsxRead(params.Arguments)
	case "xlsx_write":
		out, err = xlsxWrite(params.Arguments)
	case "xlsx_convert":
		out, err = xlsxConvert(params.Arguments)
	case "xlsx_style":
		out, err = xlsxStyle(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

func xlsxInfo(a map[string]interface{}) (string, error) {
	path, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	f, err := openWorkbook(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return "", errors.New("工作簿中没有工作表")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "文件：%s\n", path)
	fmt.Fprintf(&b, "工作表（%d）：%s\n", len(sheets), strings.Join(sheets, "、"))
	for _, sheet := range sheets {
		fmt.Fprintf(&b, "\n## %s\n", sheet)
		sr, sc, er, ec, empty, err := scanSheetExtent(f, sheet)
		if err != nil {
			return "", err
		}
		if empty {
			b.WriteString("已用区域：（空）\n")
			b.WriteString("预览（前 5 行 × 8 列）：（空）\n")
			continue
		}
		fmt.Fprintf(&b, "已用区域：%s（%d 行 × %d 列）\n", formatRange(sc, sr, ec, er), er-sr+1, ec-sc+1)
		preview, err := readRange(f, sheet, 1, 1, 8, 5)
		if err != nil {
			return "", err
		}
		preview = trimGrid(preview)
		b.WriteString("预览（前 5 行 × 8 列）：\n")
		b.WriteString(renderMarkdown(preview, true))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func xlsxRead(a map[string]interface{}) (string, error) {
	path, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	format := strings.ToLower(argString(a, "format"))
	if format == "" {
		format = "markdown"
	}
	if format != "markdown" && format != "json" {
		return "", fmt.Errorf("不支持的 format：%s（markdown / json）", argString(a, "format"))
	}
	f, err := openWorkbook(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sheet, err := pickSheet(f, argString(a, "sheet"))
	if err != nil {
		return "", err
	}
	rows, err := readSheetRows(f, sheet, argString(a, "range"))
	if err != nil {
		return "", err
	}
	header := argBoolDef(a, "header", true)
	switch format {
	case "json":
		b, err := rowsToJSON(rows, header)
		if err != nil {
			return "", err
		}
		return string(b), nil
	default:
		return renderMarkdown(rows, header), nil
	}
}

func xlsxWrite(a map[string]interface{}) (string, error) {
	path, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	if err := checkExcelExt(path); err != nil {
		return "", err
	}
	rows, err := parseWriteData(a)
	if err != nil {
		return "", err
	}
	mode := strings.ToLower(argString(a, "mode"))
	if mode == "" {
		mode = "overwrite"
	}
	if mode != "overwrite" && mode != "append" {
		return "", fmt.Errorf("不支持的 mode：%s（overwrite / append）", argString(a, "mode"))
	}

	isNew := false
	st, statErr := os.Stat(path)
	switch {
	case statErr == nil:
		if st.IsDir() {
			return "", fmt.Errorf("不是文件：%s", path)
		}
		if st.Size() > maxFileBytes {
			return "", fmt.Errorf("文件超过 %d MB 上限：%s", maxFileBytes>>20, path)
		}
	case os.IsNotExist(statErr):
		isNew = true
	default:
		return "", fmt.Errorf("读取文件信息失败：%v", statErr)
	}

	var f *excelize.File
	if isNew {
		f = excelize.NewFile()
	} else {
		f, err = openWorkbook(path)
		if err != nil {
			return "", err
		}
	}
	defer f.Close()

	sheet, err := resolveWriteSheet(f, argString(a, "sheet"), isNew)
	if err != nil {
		return "", err
	}

	startCol, startRow := 1, 1
	if startRaw := argString(a, "start"); startRaw != "" {
		startCol, startRow, err = parseCellName(startRaw)
		if err != nil {
			return "", err
		}
	} else if mode == "append" {
		sr, sc, er, ec, empty, err := scanSheetExtent(f, sheet)
		_, _ = sr, sc
		_ = ec
		if err != nil {
			return "", err
		}
		if !empty {
			startRow = er + 1
		}
	}

	maxWidth := 0
	for ri, row := range rows {
		if len(row) > maxWidth {
			maxWidth = len(row)
		}
		for ci, val := range row {
			cell, err := excelize.CoordinatesToCellName(startCol+ci, startRow+ri)
			if err != nil {
				return "", fmt.Errorf("计算写入坐标失败（第 %d 行第 %d 列）：%v", ri+1, ci+1, err)
			}
			if err := writeCell(f, sheet, cell, val); err != nil {
				return "", fmt.Errorf("写入单元格 %s 失败：%v", cell, err)
			}
		}
	}

	startCell, _ := excelize.CoordinatesToCellName(startCol, startRow)
	anchor := startCell
	if len(rows) > 0 && maxWidth > 0 {
		endCell, _ := excelize.CoordinatesToCellName(startCol+maxWidth-1, startRow+len(rows)-1)
		if endCell != startCell {
			anchor = startCell + ":" + endCell
		}
	}

	if isNew {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return "", fmt.Errorf("创建输出目录失败：%v", err)
		}
		if err := f.SaveAs(path); err != nil {
			return "", fmt.Errorf("保存工作簿失败：%v", err)
		}
	} else {
		if err := f.Save(); err != nil {
			return "", fmt.Errorf("保存工作簿失败：%v", err)
		}
	}
	return fmt.Sprintf("已写入 %d 行 × %d 列，落点 %s!%s（文件：%s）", len(rows), maxWidth, sheet, anchor, path), nil
}

func xlsxConvert(a map[string]interface{}) (string, error) {
	in, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	outRaw := argString(a, "output")
	if outRaw == "" {
		return "", errors.New("output 不能为空")
	}
	absOut, err := filepath.Abs(outRaw)
	if err != nil {
		return "", fmt.Errorf("解析输出路径失败：%v", err)
	}
	absOut = filepath.Clean(absOut)
	if strings.EqualFold(in, absOut) {
		return "", errors.New("输出文件不能覆盖输入文件")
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
	if to != "csv" && to != "tsv" && to != "json" {
		return "", fmt.Errorf("不支持的 to：%s（csv / tsv / json）", argString(a, "to"))
	}
	useGBK := false
	switch strings.ToLower(argString(a, "output_encoding")) {
	case "", "utf-8", "utf8":
	case "gbk":
		useGBK = true
	default:
		return "", fmt.Errorf("不支持的 output_encoding：%s（utf-8 / gbk）", argString(a, "output_encoding"))
	}

	f, err := openWorkbook(in)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sheet, err := pickSheet(f, argString(a, "sheet"))
	if err != nil {
		return "", err
	}
	rows, err := readSheetRows(f, sheet, argString(a, "range"))
	if err != nil {
		return "", err
	}
	header := argBoolDef(a, "header", true)

	var outBytes []byte
	switch to {
	case "json":
		outBytes, err = rowsToJSON(rows, header)
		if err != nil {
			return "", err
		}
	case "csv", "tsv":
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		if to == "tsv" {
			w.Comma = '\t'
		}
		for _, r := range rows {
			if err := w.Write(r); err != nil {
				return "", fmt.Errorf("生成 %s 失败：%v", to, err)
			}
		}
		w.Flush()
		if err := w.Error(); err != nil {
			return "", fmt.Errorf("生成 %s 失败：%v", to, err)
		}
		outBytes = buf.Bytes()
	}
	encName := "utf-8"
	if useGBK {
		encBytes, _, err := transform.Bytes(simplifiedchinese.GBK.NewEncoder(), outBytes)
		if err != nil {
			return "", fmt.Errorf("输出 GBK 失败：%v", err)
		}
		outBytes = encBytes
		encName = "gbk"
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return "", fmt.Errorf("创建输出目录失败：%v", err)
	}
	if err := os.WriteFile(absOut, outBytes, 0o644); err != nil {
		return "", fmt.Errorf("写入输出文件失败：%v", err)
	}
	return fmt.Sprintf("已转换 → %s（%s，%d 行，%d B，编码 %s）", absOut, to, len(rows), len(outBytes), encName), nil
}

func xlsxStyle(a map[string]interface{}) (string, error) {
	path, err := absFile(argString(a, "input"))
	if err != nil {
		return "", err
	}
	f, err := openWorkbook(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sheet, err := pickSheet(f, argString(a, "sheet"))
	if err != nil {
		return "", err
	}
	headerRow, err := argIntDef(a, "header_row", 1)
	if err != nil {
		return "", fmt.Errorf("header_row 必须是整数")
	}
	if headerRow < 0 {
		return "", errors.New("header_row 不能为负数")
	}

	_, _, _, ec, empty, err := scanSheetExtent(f, sheet)
	if err != nil {
		return "", err
	}
	var actions []string

	// 先应用整列数字格式（SetColStyle 会覆盖列上已有单元格样式，随后再由表头样式覆盖首行）。
	if raw, ok := a["number_format"]; ok && raw != nil {
		m, ok := raw.(map[string]interface{})
		if !ok {
			return "", errors.New("number_format 必须是对象（如 {\"C\":\"0.00\"}）")
		}
		for _, k := range sortedKeys(m) {
			format, ok := m[k].(string)
			if !ok || strings.TrimSpace(format) == "" {
				return "", fmt.Errorf("number_format 的值必须是非空格式字符串：%s", k)
			}
			_, _, norm, err := parseColRange(k)
			if err != nil {
				return "", err
			}
			fmtCopy := format
			styleID, err := f.NewStyle(&excelize.Style{CustomNumFmt: &fmtCopy})
			if err != nil {
				return "", fmt.Errorf("创建数字格式样式失败：%v", err)
			}
			if err := f.SetColStyle(sheet, norm, styleID); err != nil {
				return "", fmt.Errorf("设置列 %s 的数字格式失败：%v", norm, err)
			}
			actions = append(actions, fmt.Sprintf("数字格式 %s=%s", norm, format))
		}
	}

	// 表头：加粗 + 浅灰底。
	if headerRow > 0 && !empty && ec > 0 {
		styleID, err := f.NewStyle(&excelize.Style{
			Font: &excelize.Font{Bold: true},
			Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"F2F2F2"}},
		})
		if err != nil {
			return "", fmt.Errorf("创建表头样式失败：%v", err)
		}
		startCell, _ := excelize.CoordinatesToCellName(1, headerRow)
		endCell, _ := excelize.CoordinatesToCellName(ec, headerRow)
		if err := f.SetCellStyle(sheet, startCell, endCell, styleID); err != nil {
			return "", fmt.Errorf("设置表头样式失败：%v", err)
		}
		label := startCell
		if endCell != startCell {
			label = startCell + ":" + endCell
		}
		actions = append(actions, fmt.Sprintf("表头第 %d 行加粗+浅灰底（%s）", headerRow, label))
	}

	// 列宽。
	if raw, ok := a["col_widths"]; ok && raw != nil {
		switch v := raw.(type) {
		case map[string]interface{}:
			var parts []string
			for _, k := range sortedKeys(v) {
				w, ok := toFloat64(v[k])
				if !ok {
					return "", fmt.Errorf("列宽必须是数字：%s", k)
				}
				if err := checkColWidth(w, k); err != nil {
					return "", err
				}
				_, _, norm, err := parseColRange(k)
				if err != nil {
					return "", err
				}
				startCol, endCol := norm, norm
				if i := strings.Index(norm, ":"); i >= 0 {
					startCol, endCol = norm[:i], norm[i+1:]
				}
				if err := f.SetColWidth(sheet, startCol, endCol, w); err != nil {
					return "", fmt.Errorf("设置列宽 %s 失败：%v", norm, err)
				}
				parts = append(parts, fmt.Sprintf("%s=%s", norm, formatNum(w)))
			}
			if len(parts) > 0 {
				actions = append(actions, "列宽 "+strings.Join(parts, "、"))
			}
		default:
			w, ok := toFloat64(raw)
			if !ok {
				return "", errors.New("col_widths 必须是数字或对象（如 {\"A\":20,\"B:D\":12}）")
			}
			if err := checkColWidth(w, "col_widths"); err != nil {
				return "", err
			}
			wCopy := w
			if err := f.SetSheetProps(sheet, &excelize.SheetPropsOptions{DefaultColWidth: &wCopy}); err != nil {
				return "", fmt.Errorf("设置默认列宽失败：%v", err)
			}
			if !empty && ec > 0 {
				endCol, _ := excelize.ColumnNumberToName(ec)
				if err := f.SetColWidth(sheet, "A", endCol, w); err != nil {
					return "", fmt.Errorf("设置统一列宽失败：%v", err)
				}
			}
			actions = append(actions, fmt.Sprintf("统一列宽 %s（全表）", formatNum(w)))
		}
	}

	// 冻结首行。
	if argBoolDef(a, "freeze_header", true) {
		if err := f.SetPanes(sheet, &excelize.Panes{
			Freeze:      true,
			Split:       false,
			XSplit:      0,
			YSplit:      1,
			TopLeftCell: "A2",
			ActivePane:  "bottomLeft",
		}); err != nil {
			return "", fmt.Errorf("设置冻结首行失败：%v", err)
		}
		actions = append(actions, "冻结首行")
	} else {
		if err := f.SetPanes(sheet, &excelize.Panes{Freeze: false, Split: false}); err != nil {
			return "", fmt.Errorf("取消冻结首行失败：%v", err)
		}
		actions = append(actions, "未冻结首行")
	}

	if err := f.Save(); err != nil {
		return "", fmt.Errorf("保存工作簿失败：%v", err)
	}
	if len(actions) == 0 {
		return fmt.Sprintf("工作表 %s 无可应用的样式项", sheet), nil
	}
	return fmt.Sprintf("已设置 %s 样式：%s", sheet, strings.Join(actions, "；")), nil
}

// ── 工作簿与数据读取 ──

func checkExcelExt(path string) error {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".xlsx" && ext != ".xlsm" {
		return fmt.Errorf("仅支持 .xlsx / .xlsm 文件：%s", path)
	}
	return nil
}

func openWorkbook(path string) (*excelize.File, error) {
	if err := checkExcelExt(path); err != nil {
		return nil, err
	}
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("文件不存在：%s", path)
		}
		return nil, fmt.Errorf("读取文件信息失败：%v", err)
	}
	if st.IsDir() {
		return nil, fmt.Errorf("不是文件：%s", path)
	}
	if st.Size() > maxFileBytes {
		return nil, fmt.Errorf("文件超过 %d MB 上限：%s", maxFileBytes>>20, path)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		return nil, fmt.Errorf("打开工作簿失败：%v", err)
	}
	return f, nil
}

func pickSheet(f *excelize.File, name string) (string, error) {
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return "", errors.New("工作簿中没有工作表")
	}
	if name == "" {
		return sheets[0], nil
	}
	for _, s := range sheets {
		if s == name {
			return s, nil
		}
	}
	return "", fmt.Errorf("工作表不存在：%s（可选：%s）", name, strings.Join(sheets, "、"))
}

func resolveWriteSheet(f *excelize.File, name string, isNew bool) (string, error) {
	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return "", errors.New("工作簿中没有工作表")
	}
	if isNew {
		def := sheets[0]
		if name == "" || name == def {
			return def, nil
		}
		if err := f.SetSheetName(def, name); err != nil {
			return "", fmt.Errorf("工作表重命名失败：%v", err)
		}
		return name, nil
	}
	if name == "" {
		return sheets[0], nil
	}
	for _, s := range sheets {
		if s == name {
			return s, nil
		}
	}
	if _, err := f.NewSheet(name); err != nil {
		return "", fmt.Errorf("创建工作表 %s 失败：%v", name, err)
	}
	return name, nil
}

// scanSheetExtent 以流式方式扫描工作表，返回非空数据的已用区域（1 基坐标）。
func scanSheetExtent(f *excelize.File, sheet string) (sr, sc, er, ec int, empty bool, err error) {
	iter, err := f.Rows(sheet)
	if err != nil {
		return 0, 0, 0, 0, true, fmt.Errorf("读取工作表 %s 失败：%v", sheet, err)
	}
	defer iter.Close()
	rowNum := 0
	for iter.Next() {
		rowNum++
		cols, err := iter.Columns()
		if err != nil {
			return 0, 0, 0, 0, true, fmt.Errorf("读取工作表 %s 第 %d 行失败：%v", sheet, rowNum, err)
		}
		n := len(cols)
		if n == 0 {
			continue
		}
		first := -1
		for i, v := range cols {
			if v != "" {
				first = i
				break
			}
		}
		if first < 0 {
			// 仅含公式（尚无缓存值）的行同样占据列位置。
			first = n - 1
		}
		if sr == 0 {
			sr = rowNum
		}
		er = rowNum
		if sc == 0 || first+1 < sc {
			sc = first + 1
		}
		if n > ec {
			ec = n
		}
	}
	if err := iter.Error(); err != nil {
		return 0, 0, 0, 0, true, fmt.Errorf("读取工作表 %s 失败：%v", sheet, err)
	}
	if sr == 0 || ec == 0 {
		return 0, 0, 0, 0, true, nil
	}
	return sr, sc, er, ec, false, nil
}

// readSheetRows 读取指定区域（留空则取已用区域），并应用 10 万单元格上限与尾部空行/空列裁剪。
func readSheetRows(f *excelize.File, sheet, rangeArg string) ([][]string, error) {
	if strings.TrimSpace(rangeArg) != "" {
		startCol, startRow, endCol, endRow, err := parseRange(rangeArg)
		if err != nil {
			return nil, err
		}
		if err := checkCellLimit(sheet, startCol, startRow, endCol, endRow); err != nil {
			return nil, err
		}
		rows, err := readRange(f, sheet, startCol, startRow, endCol, endRow)
		if err != nil {
			return nil, err
		}
		return trimGrid(rows), nil
	}
	if dim, err := f.GetSheetDimension(sheet); err == nil && strings.TrimSpace(dim) != "" {
		if sc, sr, ec, er, err := parseRange(dim); err == nil {
			if cellCount(sc, sr, ec, er) > maxReadCells {
				return nil, limitError(sheet, sc, sr, ec, er)
			}
		}
	}
	sr, sc, er, ec, empty, err := scanSheetExtent(f, sheet)
	if err != nil {
		return nil, err
	}
	if empty {
		return nil, nil
	}
	if err := checkCellLimit(sheet, sc, sr, ec, er); err != nil {
		return nil, err
	}
	rows, err := readRange(f, sheet, sc, sr, ec, er)
	if err != nil {
		return nil, err
	}
	return trimGrid(rows), nil
}

func readRange(f *excelize.File, sheet string, startCol, startRow, endCol, endRow int) ([][]string, error) {
	iter, err := f.Rows(sheet)
	if err != nil {
		return nil, fmt.Errorf("读取工作表 %s 失败：%v", sheet, err)
	}
	defer iter.Close()
	width := endCol - startCol + 1
	rowNum := 0
	var out [][]string
	for iter.Next() {
		rowNum++
		if rowNum < startRow {
			continue
		}
		if rowNum > endRow {
			break
		}
		cols, err := iter.Columns()
		if err != nil {
			return nil, fmt.Errorf("读取工作表 %s 第 %d 行失败：%v", sheet, rowNum, err)
		}
		row := make([]string, width)
		for i := 0; i < width; i++ {
			idx := startCol - 1 + i
			if idx < len(cols) {
				row[i] = cols[idx]
			}
		}
		out = append(out, row)
	}
	if err := iter.Error(); err != nil {
		return nil, fmt.Errorf("读取工作表 %s 失败：%v", sheet, err)
	}
	return out, nil
}

func trimGrid(rows [][]string) [][]string {
	for len(rows) > 0 && rowEmpty(rows[len(rows)-1]) {
		rows = rows[:len(rows)-1]
	}
	if len(rows) == 0 {
		return nil
	}
	maxCol := 0
	for _, r := range rows {
		for i := len(r) - 1; i >= 0; i-- {
			if r[i] != "" {
				if i+1 > maxCol {
					maxCol = i + 1
				}
				break
			}
		}
	}
	if maxCol == 0 {
		return nil
	}
	out := make([][]string, len(rows))
	for i, r := range rows {
		row := make([]string, maxCol)
		copy(row, r)
		out[i] = row
	}
	return out
}

func rowEmpty(r []string) bool {
	for _, v := range r {
		if v != "" {
			return false
		}
	}
	return true
}

// ── 写入数据解析 ──

func parseWriteData(a map[string]interface{}) ([][]interface{}, error) {
	rawVal, exists := a["data"]
	if !exists || rawVal == nil {
		return nil, errors.New("缺少参数 data")
	}
	var raw []byte
	switch v := rawVal.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, errors.New("data 不能为空")
		}
		raw = []byte(s)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("解析 data 失败：%v", err)
		}
		raw = b
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var top interface{}
	if err := dec.Decode(&top); err != nil {
		return nil, fmt.Errorf("data 不是合法 JSON：%v", err)
	}
	arr, ok := top.([]interface{})
	if !ok {
		return nil, errors.New("data 必须是 JSON 数组（对象数组或二维数组）")
	}
	if len(arr) == 0 {
		return nil, errors.New("data 不能为空数组")
	}
	switch arr[0].(type) {
	case map[string]interface{}:
		return objectArrayToRows(arr)
	case []interface{}:
		rows := make([][]interface{}, len(arr))
		for i, item := range arr {
			sub, ok := item.([]interface{})
			if !ok {
				return nil, fmt.Errorf("二维数组第 %d 行不是数组", i+1)
			}
			if len(sub) == 0 {
				return nil, fmt.Errorf("二维数组第 %d 行为空", i+1)
			}
			rows[i] = sub
		}
		return rows, nil
	default:
		return nil, errors.New("data 必须是对象数组或二维数组")
	}
}

func objectArrayToRows(arr []interface{}) ([][]interface{}, error) {
	var header []string
	seen := map[string]bool{}
	objs := make([]map[string]interface{}, len(arr))
	for i, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, errors.New("对象数组元素必须全部是 JSON 对象")
		}
		objs[i] = m
		for _, k := range sortedKeys(m) {
			if !seen[k] {
				seen[k] = true
				header = append(header, k)
			}
		}
	}
	if len(header) == 0 {
		return nil, errors.New("data 对象没有任何字段")
	}
	rows := make([][]interface{}, 0, len(arr)+1)
	hdr := make([]interface{}, len(header))
	for i, h := range header {
		hdr[i] = h
	}
	rows = append(rows, hdr)
	for _, m := range objs {
		row := make([]interface{}, len(header))
		for i, h := range header {
			if v, ok := m[h]; ok {
				row[i] = v
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func writeCell(f *excelize.File, sheet, cell string, v interface{}) error {
	switch x := v.(type) {
	case nil:
		return f.SetCellValue(sheet, cell, nil)
	case string:
		if strings.HasPrefix(x, "=") {
			formula := strings.TrimPrefix(x, "=")
			if strings.TrimSpace(formula) != "" {
				return f.SetCellFormula(sheet, cell, formula)
			}
		}
		return f.SetCellValue(sheet, cell, x)
	case bool:
		return f.SetCellValue(sheet, cell, x)
	case json.Number:
		s := x.String()
		if !strings.ContainsAny(s, ".eE") {
			if i, err := strconv.ParseInt(s, 10, 64); err == nil {
				return f.SetCellValue(sheet, cell, i)
			}
		}
		if fl, err := x.Float64(); err == nil {
			return f.SetCellValue(sheet, cell, fl)
		}
		return f.SetCellValue(sheet, cell, s)
	case float64:
		return f.SetCellValue(sheet, cell, x)
	case float32:
		return f.SetCellValue(sheet, cell, float64(x))
	case int:
		return f.SetCellValue(sheet, cell, x)
	case int64:
		return f.SetCellValue(sheet, cell, x)
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return f.SetCellValue(sheet, cell, fmt.Sprint(x))
		}
		return f.SetCellValue(sheet, cell, string(b))
	}
}

// ── 渲染与转换 ──

func renderMarkdown(rows [][]string, header bool) string {
	if len(rows) == 0 {
		return "（空）"
	}
	width := 0
	for _, r := range rows {
		if len(r) > width {
			width = len(r)
		}
	}
	if width == 0 {
		return "（空）"
	}
	var head []string
	var data [][]string
	if header {
		head = padRow(rows[0], width)
		data = rows[1:]
	} else {
		head = make([]string, width)
		for i := range head {
			head[i] = fmt.Sprintf("列%d", i+1)
		}
		data = rows
	}
	var b strings.Builder
	b.WriteString("| " + markdownCells(head) + " |\n")
	sep := make([]string, width)
	for i := range sep {
		sep[i] = "---"
	}
	b.WriteString("| " + strings.Join(sep, " | ") + " |\n")
	for _, r := range data {
		b.WriteString("| " + markdownCells(padRow(r, width)) + " |\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func padRow(r []string, width int) []string {
	out := make([]string, width)
	copy(out, r)
	return out
}

func markdownCells(r []string) string {
	out := make([]string, len(r))
	for i, v := range r {
		out[i] = mdEscape(v)
	}
	return strings.Join(out, " | ")
}

func mdEscape(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\r\n", "<br>")
	s = strings.ReplaceAll(s, "\n", "<br>")
	s = strings.ReplaceAll(s, "\r", "<br>")
	return s
}

func rowsToJSON(rows [][]string, header bool) ([]byte, error) {
	if len(rows) == 0 {
		return []byte("[]"), nil
	}
	var payload interface{}
	if header {
		hdr := uniqueHeaders(rows[0])
		objs := make([]map[string]string, 0, len(rows)-1)
		for _, r := range rows[1:] {
			obj := make(map[string]string, len(hdr))
			for i, h := range hdr {
				v := ""
				if i < len(r) {
					v = r[i]
				}
				obj[h] = v
			}
			objs = append(objs, obj)
		}
		payload = objs
	} else {
		table := make([][]string, len(rows))
		for i, r := range rows {
			row := make([]string, len(r))
			copy(row, r)
			table[i] = row
		}
		payload = table
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("生成 JSON 失败：%v", err)
	}
	return b, nil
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

// ── 区域与坐标 ──

func parseRange(raw string) (startCol, startRow, endCol, endRow int, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, 0, 0, errors.New("range 不能为空")
	}
	s = strings.ReplaceAll(s, "$", "")
	parts := strings.Split(s, ":")
	if len(parts) > 2 {
		return 0, 0, 0, 0, fmt.Errorf("range 格式无效：%s（示例：A1:C20）", raw)
	}
	startCol, startRow, err = excelize.CellNameToCoordinates(strings.ToUpper(parts[0]))
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("range 格式无效：%s（示例：A1:C20）", raw)
	}
	if len(parts) == 1 {
		return startCol, startRow, startCol, startRow, nil
	}
	endCol, endRow, err = excelize.CellNameToCoordinates(strings.ToUpper(parts[1]))
	if err != nil {
		return 0, 0, 0, 0, fmt.Errorf("range 格式无效：%s（示例：A1:C20）", raw)
	}
	if endCol < startCol || endRow < startRow {
		return 0, 0, 0, 0, fmt.Errorf("range 起点不能大于终点：%s", raw)
	}
	return startCol, startRow, endCol, endRow, nil
}

func formatRange(startCol, startRow, endCol, endRow int) string {
	start, _ := excelize.CoordinatesToCellName(startCol, startRow)
	if startCol == endCol && startRow == endRow {
		return start
	}
	end, _ := excelize.CoordinatesToCellName(endCol, endRow)
	return start + ":" + end
}

func parseCellName(raw string) (col, row int, err error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "$", "")
	if s == "" || strings.Contains(s, ":") {
		return 0, 0, fmt.Errorf("start 必须是单个单元格坐标（如 A1）：%s", raw)
	}
	col, row, err = excelize.CellNameToCoordinates(strings.ToUpper(s))
	if err != nil {
		return 0, 0, fmt.Errorf("start 必须是单个单元格坐标（如 A1）：%s", raw)
	}
	return col, row, nil
}

func parseColRange(raw string) (minCol, maxCol int, normalized string, err error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), "$", ""))
	if s == "" {
		return 0, 0, "", errors.New("列范围不能为空")
	}
	parts := strings.Split(s, ":")
	if len(parts) > 2 {
		return 0, 0, "", fmt.Errorf("列范围格式无效：%s（示例：C 或 C:D）", raw)
	}
	minCol, err = excelize.ColumnNameToNumber(parts[0])
	if err != nil {
		return 0, 0, "", fmt.Errorf("列范围格式无效：%s（示例：C 或 C:D）", raw)
	}
	maxCol = minCol
	if len(parts) == 2 {
		maxCol, err = excelize.ColumnNameToNumber(parts[1])
		if err != nil {
			return 0, 0, "", fmt.Errorf("列范围格式无效：%s（示例：C 或 C:D）", raw)
		}
		if maxCol < minCol {
			return 0, 0, "", fmt.Errorf("列范围起点不能大于终点：%s", raw)
		}
	}
	startName, _ := excelize.ColumnNumberToName(minCol)
	endName, _ := excelize.ColumnNumberToName(maxCol)
	normalized = startName
	if maxCol != minCol {
		normalized = startName + ":" + endName
	}
	return minCol, maxCol, normalized, nil
}

func cellCount(startCol, startRow, endCol, endRow int) int64 {
	return int64(endCol-startCol+1) * int64(endRow-startRow+1)
}

func checkCellLimit(sheet string, startCol, startRow, endCol, endRow int) error {
	if cellCount(startCol, startRow, endCol, endRow) > maxReadCells {
		return limitError(sheet, startCol, startRow, endCol, endRow)
	}
	return nil
}

func limitError(sheet string, startCol, startRow, endCol, endRow int) error {
	return fmt.Errorf("工作表 %s 的读取区域 %s 共 %d 个单元格，超过上限 %d，请用 range 参数缩小范围",
		sheet, formatRange(startCol, startRow, endCol, endRow), cellCount(startCol, startRow, endCol, endRow), maxReadCells)
}

// ── 文件与参数 ──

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

func argIntDef(a map[string]interface{}, key string, def int) (int, error) {
	v, ok := a[key]
	if !ok || v == nil {
		return def, nil
	}
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < math.MinInt32 || x > math.MaxInt32 {
			return 0, fmt.Errorf("参数 %s 必须是整数", key)
		}
		return int(x), nil
	case json.Number:
		i, err := x.Int64()
		if err != nil {
			return 0, fmt.Errorf("参数 %s 必须是整数", key)
		}
		return int(i), nil
	case int:
		return x, nil
	case int64:
		return int(x), nil
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return 0, fmt.Errorf("参数 %s 必须是整数", key)
		}
		return i, nil
	default:
		return 0, fmt.Errorf("参数 %s 必须是整数", key)
	}
}

func toFloat64(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func checkColWidth(w float64, label string) error {
	if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 || w > float64(excelize.MaxColumnWidth) {
		return fmt.Errorf("列宽必须在 0 ~ %d 之间：%s", excelize.MaxColumnWidth, label)
	}
	return nil
}

func formatNum(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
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
