# 插件示例（仅演示）

> 这是给插件作者和 CI 的**示例**，不是生产插件。示例密钥只用于证明格式，不要信任或复用。

## 内容

```text
docs/examples/
├─ index.json                    # 示例签名索引
├─ index.sig.json                # 索引签名（demo-index）
├─ keys/
│  ├─ index.keys                 # demo-index 公钥（key_id=BASE64）
│  └─ author.pub                 # 示例作者公钥
├─ example-echo-1.0.0.zip        # 可安装示例包（amd64）
├─ plugin-src/main.go            # 最小只读 MCP echo 服务源码
└─ build-example.ps1             # 重新构建 amd64/386 示例包
```

- 示例包内置一个 Go 写的 MCP stdio 服务，只暴露只读 `echo` 工具。
- 示例 ZIP 是 **amd64**；386 请用 `build-example.ps1 -Arch 386` 重新构建。
- 示例索引的 `download` 指向 `https://example.com/...`；本地校验会按文件名在包目录找 ZIP。真正上架时替换成你的 HTTPS 下载地址。
- 示例私钥没有入库；`keys/` 只有公钥。

## 校验示例

```powershell
go run ./cmd/plugincheck -index docs\examples\index.json `
  -packages docs\examples `
  -keys docs\examples\keys\index.keys `
  -offline
```

期望输出：

```text
index signature OK (demo-index)
OK example-echo 1.0.0 sha256=...
OK
```

## 安装示例

客户端当前从本地 ZIP 安装：

1. 打开 设置 → 扩展 → 工具插件；
2. 本地插件 ZIP 填 `docs\examples\example-echo-1.0.0.zip`；
3. 预览 → 确认安装；
4. 启用后，对话里应出现 `mcp_plugin_example-echo_echo` 工具，调用返回 `echo:<text>`。

如果要走市场，把 `index.json` 的 `download` 换成真实 HTTPS 地址，托管 ZIP 和索引，再用 `plugin_index_url` 指向它；索引签名公钥要通过 `plugin_index_keys` 配置。

## 重新构建

```powershell
# 需要 Go 1.20.14，PowerShell 5.1+
powershell -ExecutionPolicy Bypass -File docs\examples\build-example.ps1 -Arch amd64
# 或
powershell -ExecutionPolicy Bypass -File docs\examples\build-example.ps1 -Arch 386
```

脚本会在 `docs\examples\build\` 生成新的密钥、ZIP、索引与签名；**该目录含私钥，已被 .gitignore 忽略，不要提交**。

## 作者文档

完整打包/签名/上架流程见 [`docs/plugin-development.md`](../plugin-development.md)，审核项见 [`docs/plugin-review-checklist.md`](../plugin-review-checklist.md)。
