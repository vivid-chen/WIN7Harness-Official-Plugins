# WIN7 Harness 插件包规范

> 状态：**v1（M1）已实现**：包、清单、安装/卸载、验签、权限、MCP 注册、生命周期守卫。
> **§9 索引读取/缓存/验签（SPEC-007）、市场浏览/安装/更新（SPEC-008）已实现**；依赖检查（SPEC-009）、运行时检测（SPEC-010）、同 ID 升级/回滚（SPEC-011）、统一错误模型（SPEC-012）、工具链/示例（SPEC-013）也已落地；Win7 SP1 x64 双架构实测（SPEC-014）通过。
> 本文是插件作者与市场维护者的契约；需求见 [`requirements.md`](requirements.md)，取舍见 [`decisions.md`](decisions.md)。

## 1. 目标与术语

插件是一个可安装的 ZIP，根目录包含 `harness-plugin.json` 清单；Harness 安装后把它作为**标准 MCP stdio 子进程**启动，由主程序负责校验、权限确认、启停和生命周期。

| 术语 | 含义 |
| :--- | :--- |
| 插件包 | ZIP 文件，根目录含清单，可选签名 |
| 清单 | `harness-plugin.json` |
| 签名 | `plugin.sig.json`，作者对清单原始字节的 Ed25519 签名 |
| 整包哈希 | 索引固定的 ZIP SHA256，覆盖清单、代码和资源 |
| 服务名 | `plugin_<id>`，插件在 MCP 注册表中的保留名 |
| 权限 | 清单声明的能力标签，仅用于告知，不是沙箱 |

## 2. 包格式

### 2.1 目录结构

```text
my-plugin.zip
├─ harness-plugin.json     # 必须，位于根目录，且只能有一个
├─ plugin.sig.json         # 可选；市场安装要求必须有
├─ server.exe              # 插件自己的程序/脚本/资源
├─ server.py
└─ assets/
```

### 2.2 硬性限制

| 项 | 限制 |
| :--- | :--- |
| 文件数 | ≤ 2000 |
| 单文件解压后 | ≤ 64 MB |
| 解压总量 | ≤ 256 MB |
| 压缩比 | ≤ 200:1 |
| 清单大小 | ≤ 1 MB |
| 签名文件大小 | ≤ 1 MB |

### 2.3 安全校验

解压前拒绝：

- 绝对路径、盘符路径（`C:`）、UNC（`\\server\share`）；
- `..` 路径穿越；
- 符号链接、非常规文件；
- 重复条目（同名文件）；
- 缺少根目录 `harness-plugin.json`，或根目录出现多个清单。

解压到 `plugins/.tmp/`，二次解析清单并校验相对路径，再原子重命名到 `plugins/<id>/<version>/`。任一步失败都会清理临时目录，不写配置。

## 3. 清单 `harness-plugin.json`

### 3.1 示例

```json
{
  "schema_version": 1,
  "id": "example-weather",
  "name": "天气工具",
  "version": "1.0.0",
  "description": "查询城市天气",
  "author": "example",
  "homepage": "https://example.com/weather",
  "license": "MIT",
  "api_version": 1,
  "min_app_version": "1.0.0",
  "permissions": ["process.exec", "net.http"],
  "dependencies": [],
  "runtime": [],
  "mcp": {
    "command": ".\\weather.exe",
    "args": [],
    "env": [],
    "cwd": "."
  },
  "tags": ["weather", "api"]
}
```

如果插件用 Python 提供 MCP：

```json
"mcp": {
  "command": "python.exe",
  "args": ["server.py"],
  "cwd": "."
}
```

`python.exe` 从 `PATH` 解析；`server.py` 相对 `cwd`（版本目录）解析。作者应自带 exe，或明确声明运行时要求（§6）。

### 3.2 字段

| 字段 | 类型 | 必填 | 说明 |
| :--- | :--- | :--- | :--- |
| `schema_version` | int | 是 | 必须为 `1` |
| `id` | string | 是 | `^[a-z0-9][a-z0-9_-]{0,47}$`，全局唯一 |
| `name` | string | 是 | 1–64 字符 |
| `version` | string | 是 | SemVer，如 `1.0.0` |
| `description` | string | 是 | 1–500 字符 |
| `author` | string | 是 | 1–64 字符 |
| `homepage` | string | 否 | 必须是 `https://`，≤ 300 字符 |
| `license` | string | 否 | ≤ 64 字符 |
| `api_version` | int | 是 | 必须为 `1` |
| `min_app_version` | string | 是 | SemVer；当前 Harness 低于此版本时拒绝 |
| `permissions` | string[] | 是 | 白名单，≤ 16 项，不重复 |
| `dependencies` | object[] | 否 | `{id, version}`，≤ 32 项；安装/启用前检查、卸载保护、环检测；不自动安装 |
| `runtime` | object[] | 否 | `{command, min_version}`，≤ 8 项；安装/启用/升级时检测，见 §6 |
| `mcp` | object | 是 | MCP stdio 启动定义 |
| `tags` | string[] | 否 | ≤ 8 个，每个 ≤ 24 字符 |
| `provides` | string[] | 否 | 声明的服务能力，≤ 8 项；当前支持 `audio.transcribe`，见 §3.4 |
| `settings` | object[] | 否 | 声明式设置表单，≤ 32 项；见 §3.4 |

清单使用**严格 JSON**：未知字段、尾随内容、类型错误一律拒绝，避免“看起来生效、实际被忽略”的配置。

### 3.3 `mcp` 字段

| 字段 | 说明 |
| :--- | :--- |
| `command` | 非空；不能含 NUL/换行；不能是绝对路径。裸命令从 `PATH` 解析；带 `/` 或 `\` 的相对路径锚定到版本目录；`./`/`../` 前缀会做目录逃逸检查 |
| `args` | ≤ 64 项；不能含 NUL；相对文件路径由子进程相对 `cwd` 解析 |
| `env` | ≤ 64 项，每项 `KEY=VALUE`；键不区分大小写去重；不允许覆盖 `PATH`、`SYSTEMROOT`、`WINDIR`、`COMSPEC`、`PATHEXT`、`TEMP`、`TMP`、`USERPROFILE`、`APPDATA`、`LOCALAPPDATA`、`PROGRAMFILES`、`PROGRAMFILES(X86)`、`PROGRAMDATA` |
| `cwd` | 可选，默认 `.`；必须是相对路径且位于版本目录内 |
| `http_hosts` | 可选，WASM 插件 `net.http` 的域名白名单，≤ 16 项；支持 `*.example.com`，拒绝裸 `*`、URL、端口和路径 |

> `mcp.env` 中的值会传给子进程；敏感值请由用户在插件设置或系统环境中提供，不要写进公开包。
> 只有 `mcp.command` 以 `.wasm` 结尾时 `http_hosts` 才用于 WASM 宿主；声明 `net.http` 却没有白名单会被拒绝启动。

### 3.4 服务与设置

`provides` 声明插件提供的服务，`settings` 声明由宿主渲染的设置表单；两者都是可选字段，老插件不受影响。

当前服务契约：

| 服务 | 工具 | 说明 |
| :--- | :--- | :--- |
| `audio.transcribe` | `asr.transcribe` | 接收 `{audio_path, language, format, sample_rate}`，返回 `{text}`；单次 2 分钟超时；会接触用户录音 |

`settings` 每项字段：

| 字段 | 说明 |
| :--- | :--- |
| `key` | 必填，`^[a-z][a-z0-9_]{0,47}$`，同一清单内唯一 |
| `label` | 必填，1–64 字符 |
| `type` | 必填：`string` / `secret` / `bool` / `enum` / `path` |
| `default` | 可选，≤ 1024 字节；`secret` 不允许默认值 |
| `required` | 是否必填 |
| `enum` | 仅 `enum` 类型：1–16 个选项，默认值必须在其中 |
| `help` | 可选说明，≤ 200 字符 |

设置值整体加密保存在配置里（标准模式为 DPAPI），宿主只在插件启动时注入：

- **原生 MCP**：写入 `<数据目录>/plugin-data/<id>/config.json`（0600），并注入环境变量 `WIN7H_PLUGIN_CONFIG` 指向它；插件自己的 `mcp.env` 不能覆盖该变量。
- **WASM**：宿主以 `--config` 传入同一份 JSON，模块通过 `harness.config(key)` 读取，且只能读到清单声明过的键。

设置界面在「扩展与插件 → 已装插件」中按清单渲染，保存后会重连插件。声明 `provides` 的插件同时出现在「服务引擎」卡片里，可设为默认引擎并做一次测试调用。

## 4. 权限

首版权限白名单：

| Code | 中文 | 说明 |
| :--- | :--- | :--- |
| `process.exec` | 可运行本地程序 | 插件会启动自己的进程来提供工具 |
| `fs.read` | 可读取工作区文件 | 插件可能读取工作区中的文件内容 |
| `fs.write` | 可修改工作区文件 | 插件可能创建、修改或删除工作区文件 |
| `net.http` | 可访问网络 | 插件可能向外部地址发起网络请求 |
| `env.read` | 可读取环境变量 | 插件可能读取当前用户的环境变量 |

规则：

- 未知权限、重复权限在清单解析阶段拒绝；
- 安装与启用前都必须展示权限、启动命令和“不是沙箱”提示；
- 详情页持续展示权限；
- **权限是告知式，不是运行时强制拦截**。插件以当前用户权限运行，声明 `fs.read` 并不会阻止它写文件，声明 `net.http` 也不会限制域名。

## 5. 安装布局与生命周期

### 5.1 目录

```text
%LOCALAPPDATA%\Win7Harness\
  plugins\
    .tmp\                    # 安装/卸载临时目录（与目标同卷）
    .index\                  # 索引缓存（SPEC-007 已实现）
    example-weather\
      1.0.0\
        harness-plugin.json
        plugin.sig.json
        weather.exe
```

便携模式跟随 `data` 目录（`core.LocalDataDir()`）。

### 5.2 配置记录

安装成功后在 `config.json` 追加：

```json
{
  "id": "example-weather",
  "version": "1.0.0",
  "enabled": false,
  "source": "local",
  "verified": true,
  "pubkey_fp": "0123456789abcdef"
}
```

| 字段 | 说明 |
| :--- | :--- |
| `id` / `version` | 安装的插件与版本 |
| `enabled` | 默认 `false`；启用是独立动作 |
| `previous` | 升级/回滚目标（SPEC-011 已实现） |
| `source` | `local` 或 `registry` |
| `verified` | 清单签名是否通过（不代表整包已验证） |
| `pubkey_fp` | `sha256(pubkey)` 前 8 字节的十六进制 |

### 5.3 安装流程

1. 读取根清单并严格解析/校验；
2. 若索引提供 `ExpectedSHA256`，校验整包 SHA256；
3. 若有 `plugin.sig.json`，校验清单 SHA256 + Ed25519 签名 + 公钥一致性；
4. 检查同 ID 是否已安装、发布者是否变化；
5. 解压到 `.tmp/<id>-*`，拒绝路径穿越/链接/超限；
6. 基于解压后的清单再次校验相对命令与 `cwd`；
7. 原子重命名到 `plugins/<id>/<version>/`；
8. 追加配置并保存；保存失败删除新目录并回滚配置。

市场索引安装额外要求 `RequireSignature=true` 并固定 `ExpectedPubkey` 与整包 `ExpectedSHA256`（SPEC-008 已实现）；本地安装允许无签名，但标记“未验证来源”。

### 5.4 启停、升级与卸载

- 默认禁用；启用前必须确认权限与“不是沙箱”，并检查依赖与运行时；
- 启用 = 写配置 + 重载 MCP；禁用 = 写配置 + 重载 MCP；
- 任意会话或后台调度器运行时，拒绝启用/禁用/升级/回滚/卸载（ADR-005）；
- 卸载：先 `mcp.Shutdown()` 释放文件锁 → 目录移到 `.tmp/uninstall-*` → 删除配置 → 删除回收目录；配置保存失败时恢复目录与记录；
- 升级：同 ID 新版本 SemVer 必须更高；验签/公钥/依赖/依赖者范围通过后，保留旧版本目录并写 `previous`；成功后清理更旧版本；
- 权限快照：安装/启用时记录 `ConsentedPermissions`；升级若新版本申请更多权限，默认拒绝，必须由用户在预览页确认后带 `AllowPermissionExpansion` 重试；
- 回滚：停当前 → 配置切回 `previous` → 重载 MCP；恢复上一版信任信息与权限快照；失败不改当前版本；
- 首版只回滚程序与配置，不迁移插件自有数据。

### 5.5 旧配置兼容

- 旧 `config.json` 没有 `plugins` 字段 → 空列表；
- `Clone` 深拷贝；`Normalize` 丢弃空/非法/重复 ID；
- 不根据目录是否存在自动启用插件。

## 6. 运行时要求

`runtime` 用于声明插件依赖的外部命令：

```json
"runtime": [
  {"command": "python.exe", "min_version": "3.8.0"}
]
```

- 安装/启用/升级时检测：`exec.LookPath` 找 PATH 命令，或校验插件目录内的相对随包文件；绝对路径拒绝。
- 版本探测依次尝试 `--version` / `-v` / `version`，从输出提取第一个 `\d+\.\d+(\.\d+)?`；5 秒总超时，解析失败按不满足处理。
- 单次流程内缓存结果；检测只回答“有没有、版本够不够”，**不自动下载/安装、不修改 PATH**（ADR-007）。
- 作者应优先自带 exe，或使用 Win7 自带的 `cmd.exe` / PowerShell 2.0；不要在安装时偷偷拉运行时。
- `min_app_version` 是 Harness 版本要求，与 `runtime.min_version` 是两件事。

## 7. MCP 注册

- 服务名：`plugin_<id>`；`plugin_` 为保留前缀。
- 工具名：宿主清洗为 `mcp_plugin_<id>_<tool>`；实际名称以工具列表为准，长度 ≤ 64。
- 不能覆盖内建工具；`RegisterDynamic` 会拒绝内建同名。
- 与普通 MCP 服务名冲突（不区分大小写）时跳过插件并给出警告，不替换已有连接。
- 启动时设置 `Dir` 为版本目录或 `mcp.cwd`；相对命令/参数锚定在插件目录。
- 工具信任级别为 `external`；输出超过 12 KB 时摘要并保存完整产物。
- 预算：全局最多 64 个工具、128 KB schema、16000 描述字符；单服务最多 32 个工具；插件工具与普通 MCP 共用预算。
- 单个插件启动失败只影响自己，其他 MCP/插件继续连接。

## 8. 签名 plugin.sig.json

### 8.1 结构

```json
{
  "schema_version": 1,
  "algo": "ed25519",
  "manifest_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "pubkey": "BASE64_ED25519_PUBLIC_KEY_32_BYTES",
  "signature": "BASE64_ED25519_SIGNATURE_64_BYTES"
}
```

| 字段 | 说明 |
| :--- | :--- |
| `schema_version` | 必须为 `1` |
| `algo` | 必须为 `ed25519`（大小写不敏感） |
| `manifest_sha256` | `harness-plugin.json` 原始字节的 SHA256，小写十六进制 |
| `pubkey` | Ed25519 公钥，base64（原始 32 字节） |
| `signature` | 对清单原始字节的 Ed25519 签名，base64（64 字节） |

### 8.2 规则

- 签名对象是**清单原始字节**；不得重新序列化后再验。
- 公钥指纹 = `sha256(pubkey)` 的前 8 字节十六进制（16 个字符）。
- 整包哈希 = ZIP 文件本身的 SHA256；由市场索引固定，本地安装可选提供。
- 同一 ID 升级时，若新公钥指纹与已安装记录不同，默认拒绝，必须显式确认发布者变更。
- 市场安装：签名缺失/验签失败/公钥不匹配 → 拒绝。
- 本地安装：允许无签名，标记“未验证来源”；有签名时标记“清单已签名”，但**整包代码未校验**。

### 8.3 边界

签名只证明“清单未被篡改、发布者持有对应私钥”，不证明：

- 插件代码安全；
- 发布者身份可信；
- 整包内容与清单一致（这由索引的整包 SHA256 覆盖）。

因此本地安装即使签名有效，也显示“清单已签名 / 整包未校验”；市场安装必须同时校验索引固定的整包哈希。

## 9. 索引 index.json

> 索引读取/缓存/验签（SPEC-007）、市场浏览/安装（SPEC-008）与升级/回滚（SPEC-011）均已实现。官方静态索引已上线到独立官方插件仓库 `zarakane1337-arch/WIN7Harness-Official-Plugins` 的 `registry/`；官方 registry 托管服务/审核后台已由 SPEC-030 落地（`cmd/registryserve`），市场已发布 `csv-tools`、`hash-verify`、`image-tools`、`json-tools`、`log-analyzer`、`pdf-tools`、`text-encode` 7 个插件（`example-echo` 已 yank，仅作链路冒烟）。

### 9.1 结构

```json
{
  "schema_version": 1,
  "generated_at": "2026-12-09T00:00:00Z",
  "plugins": [
    {
      "id": "example-weather",
      "name": "天气工具",
      "summary": "查询城市天气",
      "author": "example",
      "homepage": "https://example.com/weather",
      "tags": ["weather", "api"],
      "versions": [
        {
          "version": "1.0.0",
          "min_app_version": "1.0.0",
          "download": "https://example.com/plugins/weather-1.0.0.zip",
          "sha256": "LOWERCASE_HEX_SHA256_OF_ZIP",
          "size": 123456,
          "permissions": ["process.exec", "net.http"],
          "dependencies": [],
          "author_pubkey": "BASE64_ED25519_PUBLIC_KEY",
          "published_at": "2026-12-09T00:00:00Z",
          "yanked": false
        }
      ]
    }
  ]
}
```

### 9.2 索引签名

`index.sig.json`：

```json
{
  "schema_version": 1,
  "key_id": "official",
  "index_sha256": "LOWERCASE_HEX_SHA256_OF_INDEX_JSON",
  "signature": "BASE64_ED25519_SIGNATURE_OF_INDEX_JSON"
}
```

- 官方公钥内置在 `pkg/plugin.OfficialIndexPubkey`（`registry/trust/index.pub` 是同一把钥匙）；默认索引地址指向独立官方插件仓库 `zarakane1337-arch/WIN7Harness-Official-Plugins` 的 `registry/index.json`。私有源公钥必须显式导入并命名 `key_id`，不能覆盖 `official`。
- 签名缺失、未知 `key_id`、验签失败 → 拒绝使用该索引；`AllowUnsigned` 仅供开发模式，状态标记“未验证来源”。
- 索引缓存：`plugins/.index/index.json`、`index.sig.json`、`meta.json`（URL、ETag、时间、验签状态）；二次请求带 `If-None-Match`/`If-Modified-Since`，304 复用缓存。
- 网络/服务失败或离线模式：回退到上次**已验签**缓存并标记“离线/过期”；无缓存时返回明确错误。
- 启动时不自动拉取；只有市场页/用户点击检查时触发。
- 同 ID 多版本按 SemVer 选最高满足约束的稳定版；`yanked` 排除。
- 配置：`plugin_index_url` 与 `plugin_index_keys:[{key_id,pubkey}]`；`official` 为保留 key_id。默认 URL 为空时不联网；当前默认值指向 `https://raw.githubusercontent.com/zarakane1337-arch/WIN7Harness-Official-Plugins/main/registry/index.json`（国内镜像暂缓，新 Gitee 镜像仓库建立后恢复；客户端当前已关闭镜像回退），只有打开市场页或用户点击检查时才会发起请求。

## 10. 版本与兼容

- 插件 `version` 使用 SemVer；`min_app_version` 必须能被当前 Harness 满足。
- `schema_version` 与 `api_version` 目前都为 `1`；未来兼容窗口为 N 与 N-1（Q3）。
- 同 ID 只允许一个启用版本；升级/回滚见 SPEC-011。
- 旧配置没有 `plugins` 字段按空列表处理；保存可往返，不丢其他字段。
- 清单未知字段一律拒绝；索引未知顶层字段可记录警告（兼容演进，SPEC-007）。

## 11. 错误与可观测性

- 错误按阶段返回：download / verify / extract / install / deps / runtime / config / start；结构化错误含插件 ID/版本，可用 `errors.Is/As` 判断阶段。
- 每阶段有稳定中文文案；单插件失败隔离；扩展页与市场页显示最近一次错误与时间。
- 日志记录阶段、插件 ID/版本/命令/权限摘要；URL query 的 token/key/sig/secret 与敏感 `key=value` 脱敏；错误尾部最多 2048 字符。
- 安装/升级/回滚与异步市场安装有 panic 兜底，不拖垮主程序、不卡在“安装中”。
- 不记录索引全文、插件包内容、签名私钥；不内置遥测/上传。
- 诊断包包含插件配置记录与相关日志，不包含插件代码/密钥。

## 12. 安全边界

**插件不是沙箱。** 插件以当前用户权限运行，Win7 没有 AppContainer，宿主无法可靠限制文件/网络/注册表。具体来说：

- 权限声明只用于告知，不会阻止插件执行其他操作；
- 清单签名只覆盖 `harness-plugin.json`，不覆盖代码；
- 本地安装没有索引固定的整包哈希，显示“清单已签名 / 整包未校验”；
- 市场安装依赖索引签名 + 整包 SHA256 + 审核；
- 默认禁用；启用/卸载有运行态守卫；不自动更新；
- 用户应把插件当普通程序：只装可信来源，必要时在隔离 VM 中测试。

未来若要强制隔离，应增加 WASM runtime（能力白名单、内存/超时限制），而不是在 Win7 上假装进程沙箱。

WASM 运行时（ADR-014 / ADR-016）：`mcp.command` 以 `.wasm` 结尾时，宿主用内置的 wazero v1.7.3 WASI 沙箱运行模块；默认没有文件系统、网络或环境变量，只有 stdin/stdout/stderr，并受内存上限、墙钟超时与函数调用预算（`--max-wasm-calls`，默认 2,000,000；0 关闭监听器）约束。清单声明的 `mcp.args` 作为 guest argv（`--guest-arg`）透传；`mcp.env` 的键名经 `--guest-env` 透传、值只进入 wasm-host 进程环境（不进命令行），安装预览会列出这些键。宿主提供显式能力函数 `harness.log/read_file/write_file/http_get/config`：默认拒绝，读写需开启且限制在工作区内，HTTP 需显式开启并配置域名白名单，`config` 只能读取清单声明过的设置键。清单的 `fs.read`/`fs.write` 映射为文件能力，`net.http` 配合 `mcp.http_hosts` 映射为白名单 HTTP；安装预览与启用确认会展示这些能力。已装插件可在扩展页逐项授予/撤销能力，宿主能力调用有预算上限（`--max-host-calls`，默认 10000）与累计写入上限（`--max-write-mb`，默认 64 MiB）。`harness.write_file` 每次写入前记录 manifest（覆盖→备份原内容，唯一命名；新建→记 new 条目），主进程在 MCP 工具调用结束后把本次新增前态导入当前会话快照，因此 WASM 插件的写操作可用 `/undo` 回滚；备份失败则拒绝写入。插件工具调用本身仍走主程序 `ask`/`plan` 权限策略。函数预算按 guest 函数调用次数统计（含 `_start`），不是指令级燃料；单函数内的紧循环仍由墙钟超时终止。MCP stdio 已有 Rust WASI echo 回归（`TestMCPServerOverWASM`），能力函数有 `TestCapabilityHostFunctions`、预算回归 `TestHostCallBudget`/`TestWriteByteBudget`/`TestFunctionCallBudget` 与写前备份 `TestWriteBackupBeforeOverwrite`/`TestBackupManifestNewAndOverwriteSequence`。

## 13. 示例

> 完整可运行示例、签名索引、公钥、构建/校验脚本见 [`docs/examples/`](examples/)；作者打包/签名/上架流程见 [`docs/plugin-development.md`](plugin-development.md)。

### 13.1 最小包

```text
hello-plugin/
├─ harness-plugin.json
├─ plugin.sig.json
└─ hello.exe
```

清单：

```json
{
  "schema_version": 1,
  "id": "example-hello",
  "name": "Hello",
  "version": "1.0.0",
  "description": "最小 MCP 示例",
  "author": "example",
  "api_version": 1,
  "min_app_version": "1.0.0",
  "permissions": ["process.exec"],
  "mcp": {"command": ".\\hello.exe", "args": [], "env": [], "cwd": "."},
  "tags": ["example"]
}
```

打包（Windows PowerShell）：

```powershell
Compress-Archive -Path .\hello-plugin\* -DestinationPath .\hello-plugin.zip -Force
```

插件必须实现标准 MCP stdio：读取 stdin 的 JSON-RPC 行，响应 `initialize`、`tools/list`、`tools/call`。最小参考见 `internal/webchat/plugin_e2e_test.go` 里的 Python fake。

### 13.2 生成签名（示例）

> 正式发布请持久化私钥；下面每次运行都会生成新密钥，仅用于演示格式。

```go
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
)

func main() {
	manifest, _ := os.ReadFile("harness-plugin.json")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256(manifest)
	sig := ed25519.Sign(priv, manifest)
	out := map[string]interface{}{
		"schema_version":  1,
		"algo":            "ed25519",
		"manifest_sha256": hex.EncodeToString(sum[:]),
		"pubkey":          base64.StdEncoding.EncodeToString(pub),
		"signature":       base64.StdEncoding.EncodeToString(sig),
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	_ = os.WriteFile("plugin.sig.json", b, 0o644)
	_ = os.WriteFile("plugin.pub", []byte(base64.StdEncoding.EncodeToString(pub)), 0o644)
}
```

## 14. 实现状态

| 能力 | 状态 | 对应 SPEC |
| :--- | :--- | :--- |
| 包/清单/安装/卸载/验签/权限/启停/MCP 注册 | ✅ 已实现（M1） | SPEC-001 ~ 006 |
| 索引拉取/缓存/验签 | ✅ 已实现（SPEC-007） | SPEC-007 |
| 市场浏览/搜索/安装/更新 | ✅ 已实现 | SPEC-008 |
| 插件间依赖 | ✅ 安装/启用检查、卸载保护、环检测、跨索引源检查、缺失依赖一键安装（失败回滚） | SPEC-009 |
| 外部运行时检测 | ✅ 已实现（PATH/随包/版本/超时） | SPEC-010 |
| 同 ID 升级/回滚 | ✅ 已实现（保留一版；市场可更新/回滚） | SPEC-011 |
| 统一错误模型/可观测性 | ✅ 已实现（阶段/脱敏/最近错误/panic） | SPEC-012 |
| 索引校验工具/示例插件 | ✅ 已实现（plugincheck/pluginsign/示例/作者文档） | SPEC-013 |
| Win7 amd64/386 实机验证 | ✅ 已完成（Win7 SP1 x64 VM，双架构自检/UI/生命周期/断网/真实模型/评测通过） | SPEC-014 |
| CLI 插件管理 | ✅ 已实现（`pluginctl list/install/enable/disable/uninstall/rollback/check`；主程序 `plugin` 子命令） | Q6 |
| 插件提交校验 | ✅ 已实现（`cmd/submissioncheck`：`registry/submissions/` 目录约定、只读 ZIP 校验、签名/指纹、重复与发布者变更检查、JSON 报告；CI 已接入） | Q6 |
| WASM 沙箱 runtime | 已实现（WASM MCP、显式能力、能力/写入/函数调用预算、`mcp.args`/`mcp.env`、写前备份接入 `/undo`；见 SPEC-031） | ADR-014 / ADR-016 |

验证命令：

```powershell
go test ./pkg/plugin ./internal/webchat -count=1
go test ./... -count=1
node scripts/audit_ui.js
node internal/webchat/web/verify_ui.js
```

> 当前 `go test ./internal/webchat -run TestPluginMCPEndToEnd` 需要 `python.exe`；未安装 Python 的机器会 skip，作者机器上已验证通过。
