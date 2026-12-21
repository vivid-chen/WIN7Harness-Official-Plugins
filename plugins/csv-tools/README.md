# CSV Tools 插件

CSV 统计、格式转换与清洗，支持 GBK 编码。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `csv_stats` | `input`、`delimiter?`、`encoding?` | 行数/列名，每列类型、空值、唯一值、数值范围、Top 值 |
| `csv_convert` | `input`、`output`、`to?`、`delimiter?`、`out_delimiter?`、`encoding?`、`output_encoding?`、`header?` | CSV ↔ JSON / TSV |
| `csv_clean` | `input`、`output`、`dedupe?`、`trim?`、`drop_empty?`、`delimiter?`、`encoding?`、`output_encoding?` | 去空白、去空行、去重后写新文件 |

- `encoding`：`auto`（默认）/ `utf-8` / `gbk`。
- 文件上限 64 MB、50 万行。
- 输出不允许覆盖输入。

## 构建

```powershell
cd plugins\csv-tools
.\build.ps1
```

## 安装

应用 → 图标轨「扩展与插件」→「已安装插件」→ 选择 `csv-tools-0.1.0.zip`。

## 许可

MIT。依赖 [golang.org/x/text](https://pkg.go.dev/golang.org/x/text)（BSD-3-Clause）。
