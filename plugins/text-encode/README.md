# Text Encode 插件

检测与转换文本编码，处理 Win7 上常见的 GBK / UTF-8 / UTF-16 混杂文件。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `text_inspect` | `path` | 检测编码、BOM、换行符（CRLF/LF/CR），并给出预览 |
| `text_convert` | `input`、`output`、`from?`、`to?`、`eol?`、`bom?` | 转换编码；可统一换行为 `crlf`/`lf`，BOM 可选 `keep`/`add`/`remove` |

支持的编码：`utf-8`、`gbk`、`gb18030`、`utf-16le`、`utf-16be`；`from` 默认 `auto`（BOM → UTF-8 校验 → GBK → GB18030 回退）。

限制：单文件 ≤ 32 MB；输出不允许覆盖输入。

## 构建

```powershell
cd plugins\text-encode
.\build.ps1
```

## 安装

应用 → 图标轨「扩展与插件」→「已安装插件」→ 选择 `text-encode-0.1.0.zip`。

## 许可

MIT。依赖 [golang.org/x/text](https://pkg.go.dev/golang.org/x/text)（BSD-3-Clause）。
