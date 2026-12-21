# 插件目录

每个插件一个独立文件夹，互不影响（各自有 `go.mod`、清单和构建脚本）：

```text
plugins/
├─ README.md            # 本文件：目录约定
├─ _template/           # 新插件模板（复制后改名）
└─ pdf-tools/           # 示例：PDF 合并 / 拆分 / 压缩 / 加解密 …
   ├─ main.go           # MCP stdio 服务实现
   ├─ go.mod / go.sum
   ├─ harness-plugin.json
   ├─ build.ps1         # 构建 exe + 打包 ZIP
   └─ README.md
```

## 约定

- 文件夹名 = 插件 `id`（小写字母、数字、`_`、`-`），例如 `pdf-tools`。
- 每个插件用**自己的 Go module**，不要并入主仓库的 `go.mod`。
- 清单 `harness-plugin.json` 放插件根目录；`mcp.command` 用相对路径（如 `.\\pdf-tools.exe`）。
- 构建产物（`*.exe`、`*.zip`）不入库，由 `.gitignore` 忽略。
- 插件以当前用户权限运行，**不是沙箱**；只安装可信来源。

## 新建插件

1. 复制 `_template/` 为 `plugins/<你的插件 id>/`。
2. 改 `harness-plugin.json` 的 `id` / `name` / `description`。
3. 把 `go.mod` 的 module 改为 `win7harness/plugins/<你的插件 id>`（不要改回并入主 `go.mod`）。
4. 在 `main.go` 里实现 `tools/list` 与 `tools/call`。
5. `.\build.ps1` 生成 exe 与可安装 ZIP。
6. 应用 → 图标轨「扩展与插件」→「已安装插件」→ 选 ZIP 安装。

完整规范见 [插件开发指南](../docs/plugin-development.md) 与 [插件规范](../docs/plugin-spec.md)。
