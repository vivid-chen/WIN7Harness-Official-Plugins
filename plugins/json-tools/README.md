# JSON Tools 插件

JSON 格式化、按路径取值与结构化对比。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `json_format` | `source`、`indent?`、`compact?` | 格式化或压缩；`source` 可传文件路径或 JSON 文本 |
| `json_query` | `source`、`query` | 按 `a.b[0].c` 或 JSON Pointer `/a/b/0/c` 取值 |
| `json_diff` | `left`、`right` | 递归对比，列出新增 / 删除 / 修改的路径 |

数字以原始精度处理（不经过 float64）。单个输入上限 32 MB。

## 构建

```powershell
cd plugins\json-tools
.\build.ps1
```

## 安装

应用 → 图标轨「扩展与插件」→「已安装插件」→ 选择 `json-tools-0.1.0.zip`。

## 许可

MIT，仅使用 Go 标准库。
