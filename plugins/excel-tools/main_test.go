package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

func TestParseRange(t *testing.T) {
	sc, sr, ec, er, err := parseRange("A1:C20")
	if err != nil || sc != 1 || sr != 1 || ec != 3 || er != 20 {
		t.Fatalf("parseRange(A1:C20) = %d,%d,%d,%d,%v", sc, sr, ec, er, err)
	}
	if got := formatRange(sc, sr, ec, er); got != "A1:C20" {
		t.Fatalf("formatRange = %q, want A1:C20", got)
	}

	sc, sr, ec, er, err = parseRange("b3")
	if err != nil || sc != 2 || sr != 3 || ec != 2 || er != 3 {
		t.Fatalf("parseRange(b3) = %d,%d,%d,%d,%v", sc, sr, ec, er, err)
	}
	if got := formatRange(sc, sr, ec, er); got != "B3" {
		t.Fatalf("formatRange = %q, want B3", got)
	}

	sc, sr, ec, er, err = parseRange("$A$1:$B$2")
	if err != nil || sc != 1 || sr != 1 || ec != 2 || er != 2 {
		t.Fatalf("parseRange($A$1:$B$2) = %d,%d,%d,%d,%v", sc, sr, ec, er, err)
	}

	for _, bad := range []string{"", "A", "1A", "A0", "A1:B2:C3", "C3:A1", "XFE1"} {
		if _, _, _, _, err := parseRange(bad); err == nil {
			t.Errorf("parseRange(%q) 应当报错", bad)
		}
	}
}

func TestParseColRange(t *testing.T) {
	minCol, maxCol, norm, err := parseColRange("b:d")
	if err != nil || minCol != 2 || maxCol != 4 || norm != "B:D" {
		t.Fatalf("parseColRange(b:d) = %d,%d,%q,%v", minCol, maxCol, norm, err)
	}
	minCol, maxCol, norm, err = parseColRange("C")
	if err != nil || minCol != 3 || maxCol != 3 || norm != "C" {
		t.Fatalf("parseColRange(C) = %d,%d,%q,%v", minCol, maxCol, norm, err)
	}
	for _, bad := range []string{"", "1", "D:B", "A:B:C", "XFE"} {
		if _, _, _, err := parseColRange(bad); err == nil {
			t.Errorf("parseColRange(%q) 应当报错", bad)
		}
	}
}

func TestToolDefs(t *testing.T) {
	defs := toolDefs()
	if len(defs) != 5 {
		t.Fatalf("工具数量 = %d, want 5", len(defs))
	}
	want := map[string]bool{
		"xlsx_info":    false,
		"xlsx_read":    false,
		"xlsx_write":   false,
		"xlsx_convert": false,
		"xlsx_style":   false,
	}
	for _, d := range defs {
		name, _ := d["name"].(string)
		if _, ok := want[name]; !ok {
			t.Errorf("未知工具：%s", name)
			continue
		}
		want[name] = true
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("缺少工具：%s", name)
		}
	}
}

func TestWorkbookToolsEndToEnd(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "book.xlsx")

	// 1. 新建工作簿写入二维数组（含数字、字符串与公式）。
	msg, err := xlsxWrite(map[string]interface{}{
		"input": book,
		"sheet": "销售",
		"data":  `[["name","qty","price","total"],["apple",3,2.5,"=B2*C2"],["pear",5,4,"=B3*C3"]]`,
	})
	if err != nil {
		t.Fatalf("xlsxWrite 新建失败：%v", err)
	}
	for _, want := range []string{"3 行 × 4 列", "销售!A1:D3"} {
		if !strings.Contains(msg, want) {
			t.Errorf("xlsxWrite 输出缺少 %q：%s", want, msg)
		}
	}

	f, err := excelize.OpenFile(book)
	if err != nil {
		t.Fatalf("打开结果失败：%v", err)
	}
	if sheets := f.GetSheetList(); len(sheets) != 1 || sheets[0] != "销售" {
		t.Fatalf("工作表 = %v", sheets)
	}
	if v, _ := f.GetCellValue("销售", "A2"); v != "apple" {
		t.Errorf("A2 = %q", v)
	}
	if v, _ := f.GetCellValue("销售", "B2"); v != "3" {
		t.Errorf("B2 = %q", v)
	}
	if v, _ := f.GetCellValue("销售", "C2"); v != "2.5" {
		t.Errorf("C2 = %q", v)
	}
	if fm, _ := f.GetCellFormula("销售", "D2"); fm != "B2*C2" {
		t.Errorf("D2 公式 = %q", fm)
	}
	if fm, _ := f.GetCellFormula("销售", "D3"); fm != "B3*C3" {
		t.Errorf("D3 公式 = %q", fm)
	}
	_ = f.Close()

	// 2. xlsx_info。
	info, err := xlsxInfo(map[string]interface{}{"input": book})
	if err != nil {
		t.Fatalf("xlsxInfo 失败：%v", err)
	}
	for _, want := range []string{"工作表（1）：销售", "已用区域：A1:D3", "3 行 × 4 列", "| name | qty | price | total |", "| apple | 3 | 2.5 |"} {
		if !strings.Contains(info, want) {
			t.Errorf("xlsxInfo 输出缺少 %q：\n%s", want, info)
		}
	}

	// 3. xlsx_read：Markdown / JSON / 范围 / 无表头。
	md, err := xlsxRead(map[string]interface{}{"input": book})
	if err != nil {
		t.Fatalf("xlsxRead markdown 失败：%v", err)
	}
	for _, want := range []string{"| name | qty | price | total |", "| pear | 5 | 4 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("xlsxRead markdown 缺少 %q：\n%s", want, md)
		}
	}

	js, err := xlsxRead(map[string]interface{}{"input": book, "format": "json"})
	if err != nil {
		t.Fatalf("xlsxRead json 失败：%v", err)
	}
	var objs []map[string]string
	if err := json.Unmarshal([]byte(js), &objs); err != nil {
		t.Fatalf("xlsxRead json 解析失败：%v\n%s", err, js)
	}
	if len(objs) != 2 || objs[0]["name"] != "apple" || objs[1]["qty"] != "5" || objs[1]["price"] != "4" {
		t.Fatalf("xlsxRead json = %v", objs)
	}

	mdNoHeader, err := xlsxRead(map[string]interface{}{"input": book, "range": "A1:B2", "header": false})
	if err != nil {
		t.Fatalf("xlsxRead 无表头失败：%v", err)
	}
	for _, want := range []string{"| 列1 | 列2 |", "| name | qty |", "| apple | 3 |"} {
		if !strings.Contains(mdNoHeader, want) {
			t.Errorf("xlsxRead 无表头缺少 %q：\n%s", want, mdNoHeader)
		}
	}

	jsRange, err := xlsxRead(map[string]interface{}{"input": book, "range": "A1:B2", "format": "json"})
	if err != nil {
		t.Fatalf("xlsxRead 范围 json 失败：%v", err)
	}
	var rangeObjs []map[string]string
	if err := json.Unmarshal([]byte(jsRange), &rangeObjs); err != nil {
		t.Fatalf("解析范围 json 失败：%v\n%s", err, jsRange)
	}
	if len(rangeObjs) != 1 || rangeObjs[0]["name"] != "apple" || rangeObjs[0]["qty"] != "3" {
		t.Fatalf("xlsxRead 范围 json = %v", rangeObjs)
	}

	jsNoHeader, err := xlsxRead(map[string]interface{}{"input": book, "range": "A1:B2", "header": false, "format": "json"})
	if err != nil {
		t.Fatalf("xlsxRead 无表头 json 失败：%v", err)
	}
	var table [][]string
	if err := json.Unmarshal([]byte(jsNoHeader), &table); err != nil {
		t.Fatalf("解析无表头 json 失败：%v\n%s", err, jsNoHeader)
	}
	if len(table) != 2 || table[0][0] != "name" || table[1][1] != "3" {
		t.Fatalf("xlsxRead 无表头 json = %v", table)
	}

	// 4. append 模式：接在已有数据末尾之后（A4）。
	msg, err = xlsxWrite(map[string]interface{}{
		"input": book,
		"sheet": "销售",
		"mode":  "append",
		"data":  `[["banana",7,1.5,"=B4*C4"]]`,
	})
	if err != nil {
		t.Fatalf("xlsxWrite append 失败：%v", err)
	}
	for _, want := range []string{"1 行 × 4 列", "销售!A4:D4"} {
		if !strings.Contains(msg, want) {
			t.Errorf("append 输出缺少 %q：%s", want, msg)
		}
	}

	f, err = excelize.OpenFile(book)
	if err != nil {
		t.Fatalf("打开 append 结果失败：%v", err)
	}
	if v, _ := f.GetCellValue("销售", "A4"); v != "banana" {
		t.Errorf("A4 = %q", v)
	}
	if fm, _ := f.GetCellFormula("销售", "D4"); fm != "B4*C4" {
		t.Errorf("D4 公式 = %q", fm)
	}
	if v, _ := f.GetCellValue("销售", "A1"); v != "name" {
		t.Errorf("append 不应改动 A1，实际 = %q", v)
	}
	_ = f.Close()

	// 5. 指定 start 覆盖写入，且不影响其他区域。
	msg, err = xlsxWrite(map[string]interface{}{
		"input": book,
		"sheet": "销售",
		"start": "F1",
		"data":  `[["note"]]`,
	})
	if err != nil {
		t.Fatalf("xlsxWrite start 失败：%v", err)
	}
	if !strings.Contains(msg, "销售!F1") {
		t.Errorf("start 输出缺少落点：%s", msg)
	}

	// 6. 对象数组写入 + 自动创建新工作表。
	msg, err = xlsxWrite(map[string]interface{}{
		"input": book,
		"sheet": "汇总",
		"data":  []interface{}{map[string]interface{}{"b": "x", "a": 1}},
	})
	if err != nil {
		t.Fatalf("xlsxWrite 对象数组失败：%v", err)
	}
	for _, want := range []string{"2 行 × 2 列", "汇总!A1:B2"} {
		if !strings.Contains(msg, want) {
			t.Errorf("对象数组输出缺少 %q：%s", want, msg)
		}
	}

	f, err = excelize.OpenFile(book)
	if err != nil {
		t.Fatalf("打开对象数组结果失败：%v", err)
	}
	if v, _ := f.GetCellValue("销售", "F1"); v != "note" {
		t.Errorf("F1 = %q", v)
	}
	if v, _ := f.GetCellValue("销售", "A1"); v != "name" {
		t.Errorf("A1 被意外修改：%q", v)
	}
	if v, _ := f.GetCellValue("汇总", "A1"); v != "a" {
		t.Errorf("汇总 A1 = %q", v)
	}
	if v, _ := f.GetCellValue("汇总", "B1"); v != "b" {
		t.Errorf("汇总 B1 = %q", v)
	}
	if v, _ := f.GetCellValue("汇总", "A2"); v != "1" {
		t.Errorf("汇总 A2 = %q", v)
	}
	if v, _ := f.GetCellValue("汇总", "B2"); v != "x" {
		t.Errorf("汇总 B2 = %q", v)
	}
	_ = f.Close()

	// 7. xlsx_style：表头样式、列宽、数字格式、冻结首行。
	msg, err = xlsxStyle(map[string]interface{}{
		"input":         book,
		"sheet":         "销售",
		"col_widths":    map[string]interface{}{"A": float64(20), "B:D": float64(12)},
		"number_format": map[string]interface{}{"C": "0.00"},
	})
	if err != nil {
		t.Fatalf("xlsxStyle 失败：%v", err)
	}
	for _, want := range []string{"表头第 1 行加粗+浅灰底", "列宽 A=20、B:D=12", "数字格式 C=0.00", "冻结首行"} {
		if !strings.Contains(msg, want) {
			t.Errorf("xlsxStyle 输出缺少 %q：%s", want, msg)
		}
	}

	f, err = excelize.OpenFile(book)
	if err != nil {
		t.Fatalf("打开样式结果失败：%v", err)
	}
	headerStyleID, _ := f.GetCellStyle("销售", "A1")
	headerStyle, err := f.GetStyle(headerStyleID)
	if err != nil {
		t.Fatalf("GetStyle 失败：%v", err)
	}
	if headerStyle.Font == nil || !headerStyle.Font.Bold {
		t.Errorf("表头未加粗：%+v", headerStyle.Font)
	}
	if headerStyle.Fill.Type != "pattern" || len(headerStyle.Fill.Color) == 0 ||
		!strings.HasSuffix(strings.ToUpper(headerStyle.Fill.Color[0]), "F2F2F2") {
		t.Errorf("表头填充不符合预期：%+v", headerStyle.Fill)
	}
	c1StyleID, _ := f.GetCellStyle("销售", "C1")
	c1Style, _ := f.GetStyle(c1StyleID)
	if c1Style == nil || c1Style.Font == nil || !c1Style.Font.Bold {
		t.Errorf("表头 C1 样式被数字格式列样式覆盖：%+v", c1Style)
	}
	for col, want := range map[string]float64{"A": 20, "B": 12, "D": 12} {
		got, err := f.GetColWidth("销售", col)
		if err != nil || math.Abs(got-want) > 0.01 {
			t.Errorf("列 %s 宽度 = %v（%v），want %v", col, got, err, want)
		}
	}
	panes, err := f.GetPanes("销售")
	if err != nil || !panes.Freeze || panes.YSplit != 1 || panes.TopLeftCell != "A2" {
		t.Errorf("冻结首行不符合预期：%+v %v", panes, err)
	}
	colStyleID, _ := f.GetColStyle("销售", "C")
	colStyle, _ := f.GetStyle(colStyleID)
	if colStyle == nil || colStyle.CustomNumFmt == nil || *colStyle.CustomNumFmt != "0.00" {
		t.Errorf("C 列数字格式不符合预期：%+v", colStyle)
	}
	_ = f.Close()

	// 8. 统一列宽 + 取消冻结 + 跳过表头样式。
	msg, err = xlsxStyle(map[string]interface{}{
		"input":         book,
		"sheet":         "销售",
		"header_row":    float64(0),
		"col_widths":    float64(18),
		"freeze_header": false,
	})
	if err != nil {
		t.Fatalf("xlsxStyle 统一列宽失败：%v", err)
	}
	for _, want := range []string{"统一列宽 18", "未冻结首行"} {
		if !strings.Contains(msg, want) {
			t.Errorf("统一列宽输出缺少 %q：%s", want, msg)
		}
	}
	if strings.Contains(msg, "表头第") {
		t.Errorf("header_row=0 不应设置表头样式：%s", msg)
	}

	f, err = excelize.OpenFile(book)
	if err != nil {
		t.Fatalf("打开统一样式结果失败：%v", err)
	}
	for _, col := range []string{"A", "Z"} {
		got, err := f.GetColWidth("销售", col)
		if err != nil || math.Abs(got-18) > 0.01 {
			t.Errorf("统一列宽后列 %s = %v（%v），want 18", col, got, err)
		}
	}
	panes, err = f.GetPanes("销售")
	if err != nil || panes.Freeze {
		t.Errorf("freeze_header=false 后仍冻结：%+v %v", panes, err)
	}
	_ = f.Close()
}

func TestXLSXConvert(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "cn.xlsx")
	if _, err := xlsxWrite(map[string]interface{}{
		"input": book,
		"data":  `[["姓名","城市"],["张三","北京"],["李四","上海"]]`,
	}); err != nil {
		t.Fatalf("准备测试工作簿失败：%v", err)
	}

	// CSV（默认 utf-8，按扩展名判断）。
	csvOut := filepath.Join(dir, "out.csv")
	msg, err := xlsxConvert(map[string]interface{}{"input": book, "output": csvOut})
	if err != nil {
		t.Fatalf("转换为 CSV 失败：%v", err)
	}
	if !strings.Contains(msg, "csv") || !strings.Contains(msg, "utf-8") {
		t.Errorf("转换消息不符合预期：%s", msg)
	}
	raw, err := os.ReadFile(csvOut)
	if err != nil {
		t.Fatalf("读取 CSV 失败：%v", err)
	}
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatalf("解析 CSV 失败：%v", err)
	}
	if len(rows) != 3 || rows[0][0] != "姓名" || rows[1][1] != "北京" || rows[2][0] != "李四" {
		t.Fatalf("CSV 内容 = %v", rows)
	}

	// JSON（按扩展名判断）。
	jsonOut := filepath.Join(dir, "out.json")
	msg, err = xlsxConvert(map[string]interface{}{"input": book, "output": jsonOut})
	if err != nil {
		t.Fatalf("转换为 JSON 失败：%v", err)
	}
	if !strings.Contains(msg, "json") {
		t.Errorf("转换消息不符合预期：%s", msg)
	}
	raw, _ = os.ReadFile(jsonOut)
	var objs []map[string]string
	if err := json.Unmarshal(raw, &objs); err != nil {
		t.Fatalf("解析 JSON 输出失败：%v\n%s", err, raw)
	}
	if len(objs) != 2 || objs[0]["姓名"] != "张三" || objs[1]["城市"] != "上海" {
		t.Fatalf("JSON 内容 = %v", objs)
	}

	// TSV（按扩展名判断）。
	tsvOut := filepath.Join(dir, "out.tsv")
	if _, err := xlsxConvert(map[string]interface{}{"input": book, "output": tsvOut}); err != nil {
		t.Fatalf("转换为 TSV 失败：%v", err)
	}
	raw, _ = os.ReadFile(tsvOut)
	if got := string(raw); got != "姓名\t城市\n张三\t北京\n李四\t上海\n" {
		t.Errorf("TSV 内容 = %q", got)
	}

	// GBK 输出。
	gbkOut := filepath.Join(dir, "out-gbk.csv")
	msg, err = xlsxConvert(map[string]interface{}{"input": book, "output": gbkOut, "output_encoding": "gbk"})
	if err != nil {
		t.Fatalf("GBK 转换失败：%v", err)
	}
	if !strings.Contains(msg, "gbk") {
		t.Errorf("GBK 转换消息不符合预期：%s", msg)
	}
	rawGbk, err := os.ReadFile(gbkOut)
	if err != nil {
		t.Fatalf("读取 GBK 输出失败：%v", err)
	}
	if utf8.Valid(rawGbk) {
		t.Errorf("GBK 输出不应是合法 UTF-8")
	}
	decoded, _, err := transform.Bytes(simplifiedchinese.GBK.NewDecoder(), rawGbk)
	if err != nil {
		t.Fatalf("GBK 解码失败：%v", err)
	}
	rows, err = csv.NewReader(bytes.NewReader(decoded)).ReadAll()
	if err != nil {
		t.Fatalf("解析 GBK CSV 失败：%v", err)
	}
	if len(rows) != 3 || rows[0][0] != "姓名" || rows[1][1] != "北京" || rows[2][1] != "上海" {
		t.Fatalf("GBK CSV 内容 = %v", rows)
	}

	// 指定 range。
	rangeOut := filepath.Join(dir, "range.csv")
	if _, err := xlsxConvert(map[string]interface{}{"input": book, "output": rangeOut, "range": "A1:B2"}); err != nil {
		t.Fatalf("范围转换失败：%v", err)
	}
	raw, _ = os.ReadFile(rangeOut)
	rows, _ = csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if len(rows) != 2 || rows[1][0] != "张三" {
		t.Fatalf("范围转换结果 = %v", rows)
	}

	// 输出不能覆盖输入。
	if _, err := xlsxConvert(map[string]interface{}{"input": book, "output": book}); err == nil || !strings.Contains(err.Error(), "覆盖") {
		t.Fatalf("输出=输入应当报错，实际：%v", err)
	}
	// 不支持的 to / 编码。
	if _, err := xlsxConvert(map[string]interface{}{"input": book, "output": filepath.Join(dir, "x.txt"), "to": "xml"}); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("不支持的 to 应当报错，实际：%v", err)
	}
	if _, err := xlsxConvert(map[string]interface{}{"input": book, "output": filepath.Join(dir, "x.csv"), "output_encoding": "big5"}); err == nil || !strings.Contains(err.Error(), "不支持") {
		t.Fatalf("不支持的编码应当报错，实际：%v", err)
	}
}

func TestLimitsAndErrors(t *testing.T) {
	dir := t.TempDir()
	book := filepath.Join(dir, "limit.xlsx")
	if _, err := xlsxWrite(map[string]interface{}{
		"input": book,
		"data":  `[["a","b"],["1","2"]]`,
	}); err != nil {
		t.Fatalf("准备测试工作簿失败：%v", err)
	}

	// 显式范围超过 10 万单元格（26 × 5000 = 130000）。
	if _, err := xlsxRead(map[string]interface{}{"input": book, "range": "A1:Z5000"}); err == nil ||
		!strings.Contains(err.Error(), "上限") || !strings.Contains(err.Error(), "range") {
		t.Fatalf("超限读取应当报错并提示 range，实际：%v", err)
	}
	if _, err := xlsxConvert(map[string]interface{}{
		"input": book, "output": filepath.Join(dir, "x.csv"), "range": "A1:Z5000",
	}); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超限转换应当报错，实际：%v", err)
	}

	// 默认已用区域超过上限：在远处放一个单元格，使已用区域巨大。
	sparse := filepath.Join(dir, "sparse.xlsx")
	f := excelize.NewFile()
	if err := f.SetCellValue("Sheet1", "A1", "x"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetCellValue("Sheet1", "ZZ10000", "y"); err != nil {
		t.Fatal(err)
	}
	if err := f.SaveAs(sparse); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := xlsxRead(map[string]interface{}{"input": sparse}); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("默认区域超限应当报错，实际：%v", err)
	}

	// 非法输入。
	if _, err := xlsxRead(map[string]interface{}{"input": filepath.Join(dir, "missing.xlsx")}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("不存在的文件应当报错，实际：%v", err)
	}
	notExcel := filepath.Join(dir, "note.txt")
	_ = os.WriteFile(notExcel, []byte("hi"), 0o644)
	if _, err := xlsxRead(map[string]interface{}{"input": notExcel}); err == nil || !strings.Contains(err.Error(), "仅支持") {
		t.Fatalf("非 Excel 文件应当报错，实际：%v", err)
	}
	if _, err := xlsxWrite(map[string]interface{}{"input": book, "data": `{"a":1}`}); err == nil || !strings.Contains(err.Error(), "数组") {
		t.Fatalf("非数组 data 应当报错，实际：%v", err)
	}
	if _, err := xlsxWrite(map[string]interface{}{"input": book, "data": `[]`}); err == nil || !strings.Contains(err.Error(), "空数组") {
		t.Fatalf("空 data 应当报错，实际：%v", err)
	}
	if _, err := xlsxRead(map[string]interface{}{"input": book, "range": "bad"}); err == nil || !strings.Contains(err.Error(), "range") {
		t.Fatalf("非法 range 应当报错，实际：%v", err)
	}

	// 64 MB 文件上限（稀疏文件，不占实际磁盘）。
	big := filepath.Join(dir, "big.xlsx")
	if err := os.WriteFile(big, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, maxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := xlsxRead(map[string]interface{}{"input": big}); err == nil || !strings.Contains(err.Error(), "64 MB") {
		t.Fatalf("超大文件应当报错，实际：%v", err)
	}
}
