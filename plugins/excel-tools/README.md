# Excel Tools 插件

Excel（`.xlsx` / `.xlsm`）读取、写入、转换与排版，底层为纯 Go 的 [excelize](https://github.com/qax-os/excelize)。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `xlsx_info` | `input` | 工作表列表、每个工作表的已用区域（行列数）与前 5 行 × 8 列预览 |
| `xlsx_read` | `input`、`sheet?`、`range?`、`header?`、`format?` | 读取区域，输出 Markdown 表格或 JSON 对象数组 |
| `xlsx_write` | `input`、`data`、`sheet?`、`mode?`、`start?` | 写入数据（文件不存在则新建工作簿），支持公式与追加 |
| `xlsx_convert` | `input`、`output`、`sheet?`、`range?`、`header?`、`to?`、`output_encoding?` | 工作表转为 CSV / TSV / JSON，支持 GBK 输出 |
| `xlsx_style` | `input`、`sheet?`、`header_row?`、`col_widths?`、`freeze_header?`、`number_format?` | 表头加粗浅灰底、列宽、冻结首行、整列数字格式 |

### 参数说明

- `sheet`：默认第一个工作表；`xlsx_write` 中指定不存在的工作表会自动创建。
- `range`：如 `A1:C20`，留空表示已用区域。
- `header`：是否把区域首行作为表头，默认 `true`。
- `format`：`markdown`（默认）/ `json`。
- `data`：JSON 对象数组或二维数组（也可传 JSON 字符串）。对象数组的列按 key 字典序合并并生成表头行；需要控制列顺序请用二维数组。
- `mode`：`overwrite`（默认，从 `start` 开始覆盖写入）/ `append`（未指定 `start` 时接在已有数据末尾之后）。
- 写入规则：字符串以 `=` 开头按公式写入，其余按 JSON 类型（字符串/数字/布尔）写入。
- `to`：`csv` / `tsv` / `json`，默认按输出扩展名判断（其他扩展名按 csv）。
- `output_encoding`：`utf-8`（默认）/ `gbk`。
- `header_row`：表头行号，默认 1（设为 0 跳过表头样式）。
- `col_widths`：对象（如 `{"A":20,"B:D":12}`）或数字（统一列宽）。
- `freeze_header`：是否冻结首行，默认 `true`。
- `number_format`：对象（如 `{"C":"0.00"}`，列可为 `C` 或 `C:D`），对整列设置数字格式。

### 限制

- 输入文件上限 64 MB。
- 单次读取 / 转换上限 10 万单元格，超限请用 `range` 缩小范围。
- `xlsx_convert` 的输出文件不允许覆盖输入文件。

## 构建

```powershell
cd plugins\excel-tools
.\build.ps1
```

## 安装

应用 → 图标轨「扩展与插件」→「已安装插件」→ 选择 `excel-tools-0.1.0.zip`。

## 许可

MIT。依赖 [github.com/xuri/excelize/v2](https://pkg.go.dev/github.com/xuri/excelize/v2)（BSD-3-Clause）与 [golang.org/x/text](https://pkg.go.dev/golang.org/x/text)（BSD-3-Clause）。
