# Log Analyzer 插件

日志聚合摘要与正则检索。

## 工具

| 工具 | 参数 | 作用 |
| :--- | :--- | :--- |
| `log_summary` | `input` | 行数、级别分布、错误 Top（数字/十六进制/GUID 归一化）、时间范围、大小 |
| `log_grep` | `input`、`pattern`、`ignore_case?`、`limit?`、`context?` | 正则检索，带行号与上下文；先统计总数再输出 |

- 文件上限 256 MB，逐行流式处理。
- `limit` 默认 50（最大 500），`context` 默认 0（最大 5）。
- 正则为 Go RE2 语法。

## 构建

```powershell
cd plugins\log-analyzer
.\build.ps1
```

## 安装

应用 → 图标轨「扩展与插件」→「已安装插件」→ 选择 `log-analyzer-0.1.0.zip`。

## 许可

MIT，仅使用 Go 标准库。
