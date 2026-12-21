# PDF Tools 插件

给 WIN7 Harness 增加 PDF 处理工具：合并、拆分、压缩、读取信息。纯 Go 实现（[pdfcpu](https://github.com/pdfcpu/pdfcpu)），不依赖 Node/Python/Office，Win7 可直接运行。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `pdf_info` | `path` | 页数、版本、标题、作者、大小 |
| `pdf_merge` | `inputs[]`、`output`、`divider?` | 按顺序合并多个 PDF |
| `pdf_split` | `input`、`pages?`（如 `1-3,5`）、`span?`、`output_dir?` | 按页范围抽取，或每 N 页拆一份 |
| `pdf_compress` | `input`、`output`、`validate_first?` | 优化 / 压缩体积 |
| `pdf_rotate` | `input`、`output`、`rotation?`、`pages?` | 旋转页面（90/180/270） |
| `pdf_extract_images` | `input`、`output_dir?`、`pages?` | 导出文档内图片 |
| `pdf_encrypt` | `input`、`output`、`user_password`、`owner_password?`、`aes?` | 加密（AES-256） |
| `pdf_decrypt` | `input`、`output`、`password?` | 解密 |
| `pdf_pages` | `input`、`output`、`remove?`、`order?` | 删除页面或按新顺序重排 |

安全限制：只接受 `.pdf` 扩展名；单个输入 ≤ 256 MB；合并 ≤ 64 个文件；输出不允许覆盖输入文件。

## 构建

```powershell
cd plugins\pdf-tools
.\build.ps1
```

产物：`pdf-tools.exe` 与 `pdf-tools-0.1.0.zip`（清单 + exe）。

## 本地安装

1. 打开应用 → 图标轨「扩展与插件」→「已安装插件」。
2. 选择本地插件 ZIP：`plugins\pdf-tools\pdf-tools-0.1.0.zip` → 预览 → 确认安装。
3. 在对话里直接让智能体使用，例如：「把这个目录下的 a.pdf 和 b.pdf 合并成 c.pdf」。

## 直接测试 MCP（不启动应用）

```powershell
'{`"jsonrpc`":`"2.0`",`"id`":1,`"method`":`"initialize`",`"params`":{}}' | .\pdf-tools.exe
```

## 许可

本插件代码为 MIT。pdfcpu 为 Apache-2.0，见其仓库 NOTICE。
