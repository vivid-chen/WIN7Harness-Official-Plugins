# WIN7 Harness 插件开发指南

> 面向插件作者：从写一个 MCP 服务，到签名、打包、写索引、上架 PR。
> 包格式与字段以 [`plugin-spec.md`](plugin-spec.md) 为准；本文不复制字段表，避免漂移。

## 1. 先理解边界

- 插件是 **MCP stdio 子进程**，不是进程内 DLL/SO。
- 插件以当前用户权限运行，**不是沙箱**；权限声明只用于告知。
- Win7 不保证有 Node/Python；优先自带 exe，或明确声明 `runtime` 要求。
- 签名只覆盖 `harness-plugin.json`；整包由索引固定的 SHA256 覆盖。

## 2. 包结构

```text
my-plugin.zip
├─ harness-plugin.json     # 必须，根目录，唯一
├─ plugin.sig.json         # 市场安装必须有
├─ server.exe              # 你的 MCP 服务/资源
└─ ...
```

清单示例见 [`plugin-spec.md` §3](plugin-spec.md#3-清单-harness-pluginjson)，最小示例见 [`docs/examples/`](examples/)。

## 3. 实现 MCP stdio

插件从 stdin 读取一行一个 JSON-RPC，向 stdout 写回一行一个 JSON-RPC。至少实现：

- `initialize`：返回 `protocolVersion`、`capabilities.tools`、`serverInfo`
- `notifications/initialized`：不返回
- `tools/list`：返回工具名、描述、`inputSchema`
- `tools/call`：返回 `content` 文本

参考 [`docs/examples/plugin-src/main.go`](examples/plugin-src/main.go)：一个只读 `echo` 工具，不访问文件/网络。

构建：

```powershell
go build -trimpath -ldflags "-s -w" -o example-echo.exe ./docs/examples/plugin-src
```

## 4. 清单要点

- `id` 只用小写字母、数字、`_`、`-`（不能有点）。
- `version` / `min_app_version` 用 SemVer；`api_version` 当前为 `1`。
- `mcp.command`：裸命令走 PATH；带 `/`/`\` 的相对路径锚定在插件目录；绝对路径拒绝。
- `permissions` 如实声明：`process.exec`、`fs.read`、`fs.write`、`net.http`、`env.read`。
- `dependencies`：写清 `{id, version}`；安装/启用前会检查依赖者与依赖范围。
- `runtime`：声明外部命令与最低版本；客户端只检测，不自动安装。

## 5. 生成密钥与签名

工具：`cmd/pluginsign`（只使用 Go 标准库）。

```powershell
# 1) 生成作者密钥；.key 只留在本机，绝不提交
go run ./cmd/pluginsign -gen -prefix author

# 2) 签清单，输出 plugin.sig.json
go run ./cmd/pluginsign -kind plugin -key author.key -in harness-plugin.json -out plugin.sig.json

# 3) 索引签名（key_id 自定，例如 my-index）
go run ./cmd/pluginsign -kind index -key index.key -key-id my-index -in index.json -out index.sig.json
```

规则：

- 私钥不要发到聊天、Issue、PR 或构建日志。
- 发布者换钥会导致升级被拒绝，需要显式确认。
- 客户端只信任索引里登记的 `author_pubkey` 与 `plugin_index_keys` 中的索引公钥。

## 6. 打包与哈希

```powershell
Compress-Archive -Path harness-plugin.json,plugin.sig.json,server.exe `
  -DestinationPath my-plugin-1.0.0.zip -Force
Get-FileHash my-plugin-1.0.0.zip -Algorithm SHA256
(Get-Item my-plugin-1.0.0.zip).Length
```

ZIP 根目录只能有一个 `harness-plugin.json`；不要放符号链接、`..` 路径或超大文件。

## 6.1 声明式设置与服务（可选）

插件需要用户填 API Key、服务地址等配置时，在清单里声明 `settings`，宿主会渲染表单并加密保存：

```json
"settings": [
  {"key": "base_url", "label": "服务地址", "type": "string", "default": "https://api.example.com/v1"},
  {"key": "api_key", "label": "API Key", "type": "secret", "required": true}
]
```

读取方式：

- 原生插件：启动时宿主注入 `WIN7H_PLUGIN_CONFIG`，指向只含声明键的 JSON 文件；
- WASM 插件：通过宿主函数 `harness.config(key)` 读取。

要在扩展页的「服务引擎」里出现，再声明 `provides`：

```json
"provides": ["audio.transcribe"]
```

服务名、所需工具名和字段规则见 [plugin-spec.md](plugin-spec.md) §3.4。不要把自己的私钥或用户数据写进 `mcp.env`。

## 7. 写索引条目

```json
{
  "version": "1.0.0",
  "min_app_version": "1.0.0",
  "download": "https://your.host/plugins/my-plugin-1.0.0.zip",
  "sha256": "<64 位小写十六进制>",
  "size": 123456,
  "permissions": ["process.exec"],
  "dependencies": [],
  "author_pubkey": "<base64 32 字节 Ed25519 公钥>",
  "published_at": "2026-12-10T00:00:00Z"
}
```

- 索引条目必须和清单一致（ID、版本、权限、依赖、min_app_version）。
- 索引整体签名：`index.sig.json`（Ed25519 + `key_id`）。
- 客户端通过 `plugin_index_url` / `plugin_index_keys` 配置索引与公钥。

## 8. 本地校验

```powershell
go run ./cmd/plugincheck -index index.json `
  -packages . `
  -keys index.keys `
  -offline
```

工具检查：索引 schema、签名、ID/版本、下载 URL、SHA256、作者公钥、权限、依赖可解，以及本地 ZIP 的清单/签名。失败返回非零退出码并列出具体问题。

## 9. 上架 PR

官方市场走提交目录审核：插件包与索引位于独立官方插件仓库 `zarakane1337-arch/WIN7Harness-Official-Plugins`；把插件包放到 `registry/submissions/<id>/<version>/`，约定见 [`registry/submissions/README.md`](../registry/submissions/README.md)。

1. 用作者私钥签清单，确保 `plugin.sig.json` 在 ZIP 根目录。
2. 提交 PR：目录内恰好一个 ZIP，目录 ID/版本与清单完全一致。
3. PR 描述附：变更说明、权限说明、测试方式、许可证、Win7 测试结果。
4. CI 运行 `go run ./cmd/submissioncheck -submissions registry/submissions -index registry/index.json -keys registry/trust/index.keys` 并产出报告；维护者在插件市场控制台审核后合并，插件包归档到 GitHub Release，官方索引由维护者签名发布。
5. 审核按 [`plugin-review-checklist.md`](plugin-review-checklist.md) 逐项检查。

需要自己的索引源（私有分发）时，仍可按 [`registry/README.md`](../registry/README.md) 自建索引并签名。

## 10. 安全红线

- 不声明与实际不符的权限；不偷偷联网/写文件/起额外进程。
- 不做自动更新器、不下载执行远程代码、不混淆载荷。
- 不携带 API Key、私钥、Token、真实用户数据。
- 不依赖未声明的运行时；不在安装时自动装 Node/Python。
- 明确许可证；示例/文档标明“仅示例”。

## 11. 示例与模板

- [`docs/examples/`](examples/)：最小只读 `example-echo` 插件、签名索引、公钥、构建脚本。
- [`docs/examples/plugin-src/main.go`](examples/plugin-src/main.go)：MCP stdio 参考实现。
- [`docs/plugin-review-checklist.md`](plugin-review-checklist.md)：审核清单模板。
