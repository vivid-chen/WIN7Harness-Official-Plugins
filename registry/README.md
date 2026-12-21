# 官方插件索引

这个目录是 WIN7 Harness 官方插件市场的静态索引和信任根。客户端只接受签名索引；索引签名使用 `key_id=official` 的 Ed25519 公钥，公钥内置在客户端源码的 `pkg/plugin.OfficialIndexPubkey`。

## 目录

```text
registry/
├─ index.json                 # 官方索引（提交）
├─ index.sig.json             # 索引签名，key_id=official（提交）
├─ trust/
│  ├─ index.pub               # 官方索引公钥（提交）
│  ├─ index.keys              # official=BASE64，供 plugincheck 使用（提交）
│  ├─ example-author.pub      # 示例插件作者公钥（提交）
│  └─ official-author.pub     # 官方插件作者公钥（提交）
└─ plugins/
   ├─ example-echo-1.0.0.zip  # 示例插件包（提交；含 amd64+386 双架构和 run.cmd）
   ├─ pdf-tools-0.2.0.zip     # 官方 PDF 工具插件
   ├─ text-encode-0.1.0.zip   # 官方文本编码插件
   ├─ image-tools-0.1.0.zip   # 官方图片处理插件
   ├─ hash-verify-0.1.0.zip   # 官方 SHA256 清单插件
   ├─ json-tools-0.1.0.zip    # 官方 JSON 工具插件
   ├─ csv-tools-0.1.0.zip     # 官方 CSV 工具插件
   └─ log-analyzer-0.1.0.zip  # 官方日志分析插件
```

私钥只放在仓库外或被 `.gitignore` 忽略的 `keys/` 目录：

```text
keys/
├─ registry-index.key          # 官方索引签名私钥，绝不提交
├─ registry-example-author.key # 示例作者私钥，绝不提交
└─ registry-official-author.key # 官方插件作者私钥，绝不提交
```

> 本目录里的 `example-echo` 只是市场链路冒烟用例，不是生产插件（已 yank，不再在市场中展示）。它用 `cmd.exe` 选择 amd64/386 两个内置 MCP 服务，所以同一个 ZIP 可在两种架构上安装。
>
> 当前公钥指纹（2026-12-21 轮换）：官方索引 `fdd9c6766200e762`，示例作者 `e59b3a3068cdfee7`，官方作者 `b6e9e654c3b21974`。

## 默认地址

客户端默认索引地址：

```text
https://raw.githubusercontent.com/zarakane1337-arch/WIN7Harness-Official-Plugins/main/registry/index.json
```

国内镜像暂缓，新 Gitee 镜像仓库建立后恢复（客户端当前已关闭镜像回退）。

索引里的插件下载地址也必须使用可公开访问的 HTTPS 地址；当前示例指向：

```text
https://raw.githubusercontent.com/zarakane1337-arch/WIN7Harness-Official-Plugins/main/registry/plugins/example-echo-1.0.0.zip
```

## 重建 / 重新签名

需要 Go 1.20.14：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts\build-registry.ps1 `
  -Go C:\go1.20.14\bin\go.exe
```

脚本会：

1. 读取 `keys/registry-index.key` 与 `keys/registry-example-author.key`（缺失时默认失败；只有显式 `-GenKeys` 才生成新密钥，**会导致旧客户端无法验证新索引**）；
2. 构建 amd64/386 示例 MCP 服务；
3. 生成 `harness-plugin.json`、作者签名、双架构 ZIP；
4. 写 `registry/index.json`，用 `key_id=official` 签名；
5. 用 `cmd/plugincheck -offline` 自检索引、整包 SHA256、作者公钥和依赖。

发布前必须确认：

```powershell
go run ./cmd/plugincheck -index registry\index.json `
  -packages registry\plugins -keys registry\trust\index.keys -offline
```

## 本地验证

`plugincheck` 只校验索引/签名/哈希；还要确认插件真的能启动并调用工具：

```powershell
go run ./cmd/plugine2e `
  -zip registry\plugins\example-echo-1.0.0.zip `
  -id example-echo -tool echo -text hi `
  -home C:\win7h-go\w7h-e2e-official
```

Win7 上分别用 amd64/386 的 `plugine2e.exe` 跑一遍；示例包内的 `run.cmd` 会按架构选择对应 MCP 服务。

## 当前验证状态

- 2026-12-10：`plugincheck` 对 `index.json` + `index.sig.json` + ZIP 通过（`key_id=official`）。
- 2026-12-10：`plugine2e` 在 Windows 11 宿主机上分别用 amd64 和 386（WOW64）跑通 `install → enable → echo:hi → disable → uninstall`；386 路径由 `run.cmd` 选择 `example-echo-386.exe`。
- 2026-12-10：推送到 `main` 后，客户端在 Windows 11 宿主机通过默认 raw URL 成功拉取索引并验签，缓存 `meta.json` 为 `verified=true / key_id=official`；UI 探针 270/270。
- 2026-12-11：客户端 `FetchIndex` 用仓库内真实 `index.json` / `index.sig.json` 在本地 HTTP 服务上完成拉取、官方公钥验签与缓存单测；`DefaultIndexURL` 现在也是核心层的默认值，`registry/trust/index.pub` 与内置公钥由单测强制一致。
- 2026-12-11：官方示例包在 Win7 SP1 x64 VM 上跑生命周期：amd64 与 386（WOW64）全部步骤 **PASS**。`VBoxManage guestcontrol` 有时报告 `0xC0000374`，但用 `cmd.exe` 包裹时打印 `PLUGIN_E2E_EXIT=0`，说明这是被杀掉的 MCP 后代进程/会话退出码，不是 `plugine2e` 自身崩溃。顺手修复了 MCP 关闭路径重复 `exec.Cmd.Wait` 和对已退出进程重复 `TerminateProcess` 的竞态。
- 2026-12-11：该 Win7 VM 的公网 DNS 把 GitHub 解析到 `127.0.0.1`，Gitee CDN 的 HTTPS 也超时（同一 VM 访问百度正常）。改用 VirtualBox NAT 宿主地址 `10.0.2.2` 的本地 HTTP 镜像验证客户端路径：
  - amd64 / 386 在线拉取：`verified=true key_id=official count=1 from_cache=false`
  - amd64 断网缓存：`verified=true from_cache=true offline=true`
- 尚未完成：默认公网 URL 在该 VM 的可达性（受 VM DNS/网络限制，不是客户端验签失败）。在可正常访问 GitHub 的 Win7 VM 上仍可直接复测。
- 2026-12-21：轮换索引/作者密钥（三把新钥），`example-echo` 与 7 个官方插件用新钥重签并重建 ZIP，索引由新官方索引密钥重签（`key_id=official`）；`example-echo` 保持 `yanked=true`。

## 维护工具

`cmd/registryadmin` 直接改索引并重新签名（不会上传）：

```powershell
go run ./cmd/registryadmin add `
  -zip registry\plugins\example-echo-1.0.0.zip `
  -download https://raw.githubusercontent.com/zarakane1337-arch/WIN7Harness-Official-Plugins/main/registry/plugins/example-echo-1.0.0.zip `
  -key keys\registry-index.key

go run ./cmd/registryadmin yank -id example-echo -version 1.0.0 -key keys\registry-index.key
go run ./cmd/registryadmin sign -key keys\registry-index.key
go run ./cmd/registryadmin list
```

`add` 会从 ZIP 读取清单与作者签名，校验作者签名，计算整包 SHA256/size，再写 `index.json` 和 `index.sig.json`。`-key-id` 默认 `official`；使用官方 key_id 时会校验私钥指纹与内置公钥一致。

## Registry 服务（MVP）

`cmd/registryserve` 提供上传/审核/审计的最小后端；它不持有索引私钥。

```powershell
go run ./cmd/registryserve `
  -addr 127.0.0.1:8092 `
  -data registry-data `
  -public registry `
  -public-url https://your.host/registry `
  -admin-token dev-token `
  -maintainers your-github-login
```

- 上传：`POST /api/v1/submissions`（multipart `zip`，Authorization: Bearer）；同版本默认拒绝，维护者可用 `replace=1`、`replace_reason`、`expected_sha256` 显式替换
- 列表/详情：`GET /api/v1/submissions`
- 审核：`POST /api/v1/submissions/{id}/review`，JSON `{"decision":"approve","reason":"..."}`
- 审计：`GET /api/v1/audit`
- SLA 队列/指标：`GET /api/v1/queue`、`GET /api/v1/metrics`（配置 `-review-sla 168h`）
- 审核通过只把包放进 `plugins/` 并写 `pending.json`；之后用 `registryadmin add` 更新并签名索引。
- GitHub OAuth 需配置 `-github-client-id` / `-github-client-secret` / `-base-url`，或设置 `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET`（推荐，避免密钥进命令行历史）；当前 MVP 也支持 Bearer token 做本地与自动化。
- 已带每 IP 限流、上传大小限制、可配置扫描钩子（`-scanner-exe` / `-scanner-args`）和备份/恢复：

  ```powershell
  # 停服务后备份 / 恢复
  go run ./cmd/registryserve -backup D:\backup\registry-20261211.zip
  go run ./cmd/registryserve -restore D:\backup\registry-20261211.zip
  ```

- 病毒/内容扫描钩子：`-scanner-exe` 指定外部扫描程序、`-scanner-args` 传参（`%FILE%` 替换为待检 ZIP 的绝对路径；未写 `%FILE%` 时自动把路径追加到参数末尾）。扫描程序非零退出码即拒绝上传，单次超时 2 分钟；不配置则不做内容扫描。例如接入 ClamAV：

  ```powershell
  go run ./cmd/registryserve -scanner-exe "C:\Program Files\ClamAV\clamscan.exe" -scanner-args "--no-summary --stdout %FILE%"
  ```

- 多审核者用 `-required-approvals N` 配置（默认 1）；GitHub OAuth 已于 2026-12-12 用真实账号联调成功。
- 显式替换同样要过多审核者；审核通过时旧包归档到 `replaced/`，`pending.json` 会记录旧/新 SHA256 和原因。

## 新增插件

1. 按 [插件开发指南](../docs/plugin-development.md) 打包并签名；作者私钥不能入库。
2. 把 ZIP 放到 `registry/plugins/`（或你自己的 HTTPS 托管），记下 SHA256 和 size。
3. 在 `registry/index.json` 增加版本条目，填 `author_pubkey`、`download`、`sha256`、`size`、`permissions`、`dependencies`、`min_app_version`。
4. 用 `scripts/build-registry.ps1` 或 `cmd/pluginsign` 重新签 `index.sig.json`。
5. 跑 `plugincheck`，提 PR 并附 [审核清单](../docs/plugin-review-checklist.md) 要求的证据。
6. 合并后确认新仓库 GitHub raw 地址可访问（国内镜像暂缓，新 Gitee 镜像仓库建立后恢复；客户端当前已关闭镜像回退）；客户端只缓存**已验签**索引。

## 密钥管理

- 官方索引私钥是插件市场的信任根：泄露后可签发恶意索引。必须离线备份，最好放 CI secret 或硬件密钥库。
- `registry/trust/index.pub` 与 `pkg/plugin/index.go` 的 `OfficialIndexPubkey` 必须完全一致；`go test ./pkg/plugin -run TestOfficial` 会检查。
- 轮换索引密钥需要发布新版客户端内置新公钥；旧客户端无法验证新索引，这是 Ed25519 信任根的预期行为。
- 作者私钥泄漏只影响该插件发布者，轮换后同 ID 升级会要求用户显式确认发布者变更。

## 安全边界

索引签名只证明“索引内容由官方私钥签发”，不证明插件代码安全。插件仍以当前用户权限运行，`permissions` 只是告知；市场审核、整包 SHA256 和作者签名共同构成供应链信任链，但不是沙箱。
