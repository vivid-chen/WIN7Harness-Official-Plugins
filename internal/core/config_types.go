package core

import "strings"

// Provider 描述一个模型服务端点。
// Protocol 选择模型 API 协议：空/chat 为 OpenAI Chat Completions（默认，
// 兼容 /chat/completions 服务），responses 为 OpenAI Responses API，
// anthropic 为 Anthropic Messages，gemini 为 Google Gemini generateContent。
type Provider struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BaseURL  string `json:"base_url"`
	Protocol string `json:"protocol,omitempty"`
	// APIKey 只在内存里保存明文；落盘时清空，改为写 APIKeyEnc。
	APIKey string `json:"api_key,omitempty"`
	// APIKeyEnc 是 DPAPI 加密后的 Key（dpapi:v1:base64）；拷贝到
	// 其他 Windows 用户/机器上无法解密，加载时会提示重新填写。
	APIKeyEnc string `json:"api_key_enc,omitempty"`
	// KeyLoaded 表示本次启动是否成功把 APIKeyEnc 解成了 APIKey。
	// 用于区分“用户显式清空 Key”和“密文暂时解不开”：前者应删除密文，
	// 后者必须保留密文，避免一次解密失败就把可恢复的 Key 永久抹掉。
	KeyLoaded bool                         `json:"-"`
	Model     string                       `json:"model"`
	Models    []string                     `json:"models,omitempty"`
	ModelCaps map[string]ModelCapabilities `json:"model_caps,omitempty"`
	Local     bool                         `json:"local,omitempty"`
	NoAuth    bool                         `json:"no_auth,omitempty"`
}

// Hook 在工具执行前后触发的本地命令。退出码非 0 时 pre_tool 会阻止本次工具执行。
type Hook struct {
	Event      string `json:"event"`   // pre_tool | post_tool | turn_end
	Match      string `json:"match"`   // 工具名，支持 * 通配与逗号分隔多个
	Command    string `json:"command"` // 要执行的命令行
	TimeoutSec int    `json:"timeout"` // 超时秒数，默认 30
}

// MCPServer 一个 MCP 服务。配了 Command 走本地 stdio，配了 URL 走远程 HTTP/SSE。
type MCPServer struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Env     []string `json:"env,omitempty"`     // 形如 KEY=VALUE
	URL     string   `json:"url,omitempty"`     // 远程 MCP 地址，如 https://mcp.example.com/mcp
	Headers []string `json:"headers,omitempty"` // 远程请求头，形如 Authorization: Bearer xxx
	Enabled bool     `json:"enabled"`
	// Dir 是本地 stdio 进程的工作目录；插件用它把相对命令与参数锚定在版本目录。
	Dir string `json:"dir,omitempty"`
}

// PluginConfig 是一个已安装工具插件的配置记录。
// 只保存 ID/版本/状态，安装路径由 LocalDataDir()/plugins 推导，兼容便携模式。
type PluginConfig struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	Enabled  bool   `json:"enabled"`
	Previous string `json:"previous,omitempty"` // 回滚目标版本
	Source   string `json:"source,omitempty"`   // registry | local
	// IndexURL 是安装来源索引地址（市场安装时记录），用于跨索引源依赖检查。
	IndexURL string `json:"index_url,omitempty"`
	// PreviousIndexURL 保存上一版的来源索引，回滚时恢复。
	PreviousIndexURL string `json:"previous_index_url,omitempty"`
	// PreviousVerified / PreviousPubkeyFingerprint 保存上一版的信任信息，
	// 回滚时恢复，避免只凭磁盘签名文件重新推断。
	PreviousVerified          bool   `json:"previous_verified,omitempty"`
	PreviousPubkeyFingerprint string `json:"previous_pubkey_fp,omitempty"`
	// Verified 表示安装时作者签名已通过校验；false 即“未验证来源”。
	Verified bool `json:"verified,omitempty"`
	// PubkeyFingerprint 是作者公钥指纹，用于展示与升级时的发布者变更检测。
	PubkeyFingerprint string `json:"pubkey_fp,omitempty"`
	// DisabledCapabilities 是用户显式撤销的 WASM 能力（fs.read/fs.write/net.http）。
	// 旧配置没有该字段时视为清单声明的能力全部授予。
	DisabledCapabilities []string `json:"disabled_caps,omitempty"`
	// ConsentedPermissions 是用户在安装/启用时确认过的权限快照。
	// 升级若申请更多权限，必须显式确认后才能继续。旧配置为空表示未知。
	ConsentedPermissions []string `json:"consented_permissions,omitempty"`
	// SettingsEnc 是插件声明式设置的值，整体加密存储（secret 与非 secret 一视同仁）。
	// 键必须在插件清单 settings 里声明；运行时用 PluginSetting 解密读取。
	SettingsEnc map[string]string `json:"settings_enc,omitempty"`
}

// PluginIndexKey 是私有插件索引的受信任公钥。
// key_id 为 official 的项会被忽略，官方公钥只能由构建注入。
type PluginIndexKey struct {
	KeyID  string `json:"key_id"`
	Pubkey string `json:"pubkey"` // base64 原始 32 字节 Ed25519 公钥
}

// IsRemote 判断是否为远程 MCP。
func (m MCPServer) IsRemote() bool { return m.URL != "" }

// Target 返回一句人类可读的连接目标。
func (m MCPServer) Target() string {
	if m.URL != "" {
		return m.URL
	}
	return strings.TrimSpace(m.Command + " " + strings.Join(m.Args, " "))
}

// Redacted 返回隐去密钥的头信息，用于日志与界面展示。
func (m MCPServer) Redacted() []string {
	var out []string
	for _, h := range m.Headers {
		k, v, ok := strings.Cut(h, ":")
		if !ok {
			// 畸形头没有冒号：只要整串疑似凭据就整段打码，不能原样外发。
			if looksSecretValue(h) || looksSecretToken(h) {
				out = append(out, "***")
			} else {
				out = append(out, h)
			}
			continue
		}
		if looksSecret(k) || looksSecretValue(v) || looksSecretToken(v) {
			out = append(out, strings.TrimSpace(k)+": ***")
			continue
		}
		out = append(out, strings.TrimSpace(k)+": "+strings.TrimSpace(v))
	}
	return out
}

func looksSecret(key string) bool {
	k := strings.ToLower(key)
	for _, w := range []string{"authorization", "token", "key", "secret", "cookie"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// Config 是全局配置，落盘为 %APPDATA%\WIN7Harness\config.json。
type Config struct {
	Version       string `json:"version"`
	PresetVersion int    `json:"preset_version"`
	Onboarded     bool   `json:"onboarded"`

	Providers      []Provider `json:"providers"`
	ActiveProvider int        `json:"active_provider"`

	// PortableSecrets 是便携模式下用“U 盘密码”加密的 Key 集合。
	// 格式 pwd:v1:...；标准模式不写这个字段，DPAPI 密文和它互斥。
	PortableSecrets string `json:"portable_secrets,omitempty"`

	// 网络：TLS 兜底与代理。代理默认跟随系统（WinINET）设置。
	TLSInsecure bool   `json:"tls_insecure,omitempty"` // 跳过证书校验，仅排障用
	TLSExtraCA  string `json:"tls_extra_ca,omitempty"` // 补充根证书 PEM 路径
	ProxyMode   string `json:"proxy_mode,omitempty"`   // system | direct | manual
	ProxyURL    string `json:"proxy_url,omitempty"`    // 手动代理，如 http://127.0.0.1:7890

	Model       string  `json:"model"`
	Temperature float64 `json:"temperature"`
	// MaxTokens 单次回复最大 token 数；0（默认）表示按所选模型自动决定。
	MaxTokens  int `json:"max_tokens"`
	TimeoutSec int `json:"timeout_sec"`

	SystemPrompt string `json:"system_prompt"`
	// WorkDir 是默认工作目录：新会话默认用它，单个会话可以在会话内改成别的目录。
	WorkDir string `json:"work_dir"`
	// RecentDirs 是最近用过的工作区，供会话内切换时一键选回。
	RecentDirs []string `json:"recent_dirs,omitempty"`

	Theme     string `json:"theme"`      // dark | light | hc（高对比）
	FontScale int    `json:"font_scale"` // 内容文字缩放百分比 80~200
	// 窗口位置与尺寸记忆（非全屏普通窗口）
	WinX   int  `json:"win_x,omitempty"`
	WinY   int  `json:"win_y,omitempty"`
	WinW   int  `json:"win_w,omitempty"`
	WinH   int  `json:"win_h,omitempty"`
	WinMax bool `json:"win_max,omitempty"`
	// DisableGPU 禁用主界面 WebView2 GPU 加速（重启生效），适合无 3D 加速的 Win7 VM / RDP。
	DisableGPU bool `json:"disable_gpu,omitempty"`
	// VMMode 前端虚拟机省资源模式：关闭过渡动画、持续动画与大阴影。
	VMMode bool `json:"vm_mode,omitempty"`
	// OfflineMode 纯内网/离线模式：跳过外网更新检查与公网搜索。
	OfflineMode bool `json:"offline_mode,omitempty"`
	// WebFetchAllowIntranet 允许 web_fetch 访问浏览器白名单内的内网域名。
	WebFetchAllowIntranet bool `json:"web_fetch_allow_intranet,omitempty"`
	// TrustedUNC 受信任的 UNC 共享目录前缀（如 \\vmware-host\Shared Folders），免重复弹窗确认。
	TrustedUNC  []string `json:"trusted_unc,omitempty"`
	AutoApprove bool     `json:"auto_approve"`  // 自动执行低危命令（写文件/读文件）
	SendOnEnter bool     `json:"send_on_enter"` // Enter 发送，Shift+Enter 换行
	DiffPreview string   `json:"diff_preview"`  // 写盘前差异预览：off | large | always
	// KeyBindings 是"动作 -> 组合键"的可覆盖映射，如 {"historySearch":"ctrl+r"}。
	// 缺失项由 DefaultConfig 兜底，旧配置文件无需修改即可用。
	KeyBindings  map[string]string `json:"keybindings,omitempty"`
	ShowThinking bool              `json:"show_thinking"`
	MaxSubTasks  int               `json:"max_sub_tasks"` // 批量派发子任务上限 1..8，默认 3
	// ReasoningEffort 控制支持该参数的模型思考强度：auto（默认，不发送）/
	// low / medium / high。只对明确支持 OpenAI reasoning_effort 的端点生效；
	// 不支持时请求会自动降级重试。
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	// LowMemory 低内存模式：为 32 位进程与小内存机器收紧上下文预算、工具输出、
	// 索引规模与图片尺寸，代价是能读的内容变少（详见 core.MemProfile）。
	LowMemory bool `json:"low_memory,omitempty"`
	// VerifyMode 自动验证：改完代码后自动跑构建 + 测试，失败把摘要交回模型继续修。
	// off | auto，空值表示关闭（用 /verify on 打开）。
	VerifyMode string `json:"verify_mode,omitempty"`
	// CostBoard 在状态栏显示实时成本与缓存命中率（默认开启，可在设置里关掉）。
	CostBoard bool `json:"cost_board,omitempty"`
	// RouterOn 模型路由：上下文压缩与只读子代理改用 FastModel，主对话不变。
	// 默认关闭——省钱的前提是"快速模型够用"，这个判断交给用户，不替他做。
	RouterOn bool `json:"router_on,omitempty"`
	// FastModel 轻任务模型；为空时即便 RouterOn 打开也全部走主模型。
	FastModel string `json:"fast_model,omitempty"`
	// —— 手机远程指挥台（v1.27）——
	// 默认关闭：这不是"默认该开"的功能。开了它，同一局域网内任何设备
	// 都有可能摸到这台机器上的对话，必须由用户自己决定打开。
	RemoteEnabled bool `json:"remote_enabled,omitempty"`
	RemotePort    int  `json:"remote_port,omitempty"` // 默认 8765
	// RemoteLAN 监听所有网卡（手机可访问）；false 时只监听 127.0.0.1，
	// 相当于"本机浏览器预览"，不给局域网留口子。
	RemoteLAN bool `json:"remote_lan,omitempty"`
	// RemoteHTTPS（v1.28）用自签证书走 TLS。局域网里有别人的 Wi-Fi 时
	// 开着更稳：配对码和指令不再明文过网。
	// 代价是手机第一次访问会多一次"继续访问"的确认，所以默认关闭。
	RemoteHTTPS bool `json:"remote_https,omitempty"`
	// RemoteApproval（v1.28）把需要确认的高危操作同步推到手机，
	// 手机点了就算答复。默认开启：开了指挥台的人基本都在等这个。
	RemoteApproval bool `json:"remote_approval,omitempty"`
	// RemoteApprovalSet 区分"没配置过"与"配置成 false"。
	RemoteApprovalSet bool `json:"remote_approval_set,omitempty"`

	// —— 更新检查（v1.27）——
	// UpdateURL 是更新清单地址（JSON）。为空则更新检查整体不可用，
	// 不做任何默认联网行为。
	UpdateURL string `json:"update_url,omitempty"`
	// CheckUpdateOnStart 启动时静默查一次；只提示，不自动下载替换。
	CheckUpdateOnStart bool `json:"check_update_on_start,omitempty"`
	// UpdateSource 更新源：github（Releases API + SHA256SUMS）| manifest（签名清单）。
	UpdateSource string `json:"update_source,omitempty"`
	// UpdateRepo 是 GitHub 仓库 owner/repo，只接受字母数字下划线点划线，防止 URL 注入。
	UpdateRepo string `json:"update_repo,omitempty"`
	// AutoDownloadUpdate 在发现新版本时后台下载并校验，暂存到 updates 目录；
	// 不自动替换正在运行的 exe，重启后由用户确认安装。
	AutoDownloadUpdate bool `json:"auto_download_update,omitempty"`

	// SubTaskMaxChars 单个子任务回灌给主对话的字数上限，0 表示默认 6000。
	// 子代理能读一万行日志，主对话只需要它的判断，不设上限等于让一次派发吃掉半屏上下文。
	SubTaskMaxChars int `json:"sub_task_max_chars,omitempty"`

	// 本地命令钩子：工具执行前后、每轮结束时触发，用于自动格式化、检查、通知。
	Hooks []Hook `json:"hooks,omitempty"`
	// 价格（每百万 token，美元），仅用于本地估算，不联网查询。
	PriceIn  float64 `json:"price_in"`
	PriceOut float64 `json:"price_out"`

	// 预算护栏：0 表示不限制。会话累计用量触及上限时自动停止继续调用模型，
	// 只提示、不改配置、不扣费，用户可显式继续。
	MaxCost      float64 `json:"max_cost"`      // 单会话累计花费上限（美元）
	BudgetTokens int     `json:"budget_tokens"` // 单会话累计 token 上限
	BudgetWarn   bool    `json:"budget_warn"`   // 达到 80% 时是否提示
	// MaxToolRounds 单次请求内的工具循环轮数上限。0（默认）表示使用
	// DefaultToolRounds（40）；正数按用户设置。撞顶不会失败，而是暂停
	// 问用户要不要继续（同意则翻倍）。
	MaxToolRounds int `json:"max_tool_rounds,omitempty"`
	// ContextWindow 模型的上下文窗口（token）。自动压缩阈值按它算：
	// 换了窗口更大的模型，就不该还沿用旧模型的小阈值。0 = 按 128k 估算。
	ContextWindow int `json:"context_window,omitempty"`
	// ToolProfile 控制每轮发给模型的工具定义：auto（默认，按窗口自动）/ full / core / plan。
	// plan 模式另外会强制只读，和这里的值无关。
	// 工具太多会挤占上下文，也会诱导模型调用用不上的工具。
	ToolProfile string `json:"tool_profile,omitempty"`
	// DisabledSkills 禁用指定技能（内置技能也可禁用），按名称不区分大小写。
	DisabledSkills []string `json:"disabled_skills,omitempty"`
	// PromptCache 控制 Anthropic 风格 cache_control：auto（默认，只对已知网关）/ off / anthropic。
	PromptCache string `json:"prompt_cache,omitempty"`
	// MemoryAutoSummary 开启后，每轮对话结束静默 15 秒会自动调用模型提取长期记忆并去重/合并；
	// 默认关闭（额外 token 成本）。
	MemoryAutoSummary bool `json:"memory_auto_summary,omitempty"`
	// ParamMode 记录设置页「运行模式」的当前选择：chat / engineering / deep / plan / custom。
	// 它只是预设标记，真正生效的是 MaxTokens、ContextWindow、ToolProfile、MaxToolRounds；
	// 空串表示旧配置，由界面按现有参数反推。
	ParamMode string `json:"param_mode,omitempty"`
	// SubAgentTimeoutSec 单个子代理任务的超时（秒）。0 = 默认 20 分钟。
	// 老值硬编码 8 分钟，分析一个大模块 + 跑一次构建必然超时。
	SubAgentTimeoutSec int `json:"subagent_timeout_sec,omitempty"`
	// MCP 服务列表，启动时按需连接，工具自动并入工具集。
	MCPServers []MCPServer `json:"mcp_servers,omitempty"`
	// Plugins 是已安装的工具插件记录；插件通过独立 MCP 进程提供工具。
	Plugins []PluginConfig `json:"plugins,omitempty"`
	// PluginIndexURL 是插件市场索引地址；空表示未配置，不自动联网。
	PluginIndexURL string `json:"plugin_index_url,omitempty"`
	// PluginIndexKeys 是私有索引的受信任公钥；key_id=official 的项会被忽略。
	PluginIndexKeys []PluginIndexKey `json:"plugin_index_keys,omitempty"`
	// PluginServices 记录每类服务选中的插件 ID，如 audio.transcribe -> asr-cloud。
	PluginServices map[string]string `json:"plugin_services,omitempty"`

	// PermMode 权限模式：ask（默认，写操作询问）/ auto（自动）/ plan（只读）。
	PermMode string `json:"perm_mode,omitempty"`
	// PermRules 权限规则，形如 "allow:run_command:go *"、"deny:run_command:rm -rf *"。
	PermRules []string `json:"perm_rules,omitempty"`
	// PermDirs 允许写入的额外目录（工作区之外）。
	PermDirs []string `json:"perm_dirs,omitempty"`
	// SandboxMode 子进程沙箱：off（默认）/ restricted（禁用最大权限）/ low（restricted + Low IL）。
	// low 会让子进程无法写普通中完整性目录，适合只读命令；需要写工作区时用 restricted 或 off。
	SandboxMode string `json:"sandbox_mode,omitempty"`

	// Browser 浏览器自动化与内网网页爬取配置。
	Browser BrowserConfig `json:"browser,omitempty"`
}

// BrowserConfig 控制内置浏览器级 Computer Use 与内网网页抓取。
type BrowserConfig struct {
	Enabled             bool     `json:"enabled,omitempty"`
	Engine              string   `json:"engine,omitempty"`                 // auto | webview2 | chromium109 | chrome | edge | cdp_url
	ExecutablePath      string   `json:"executable_path,omitempty"`        // 可选：手动指定 chrome/msedge/Chromium 109 路径（优先于内置路径）
	CDPURL              string   `json:"cdp_url,omitempty"`                // engine=cdp_url 时的地址，如 http://127.0.0.1:9222
	Mode                string   `json:"mode,omitempty"`                   // readonly（默认）| interactive
	BlockPostInReadOnly bool     `json:"block_post_in_readonly,omitempty"` // 只读模式下是否额外拦截 HTTP POST
	AllowedHosts        []string `json:"allowed_hosts,omitempty"`          // 内网域名/网段白名单
	// AllowedLocalPaths 是额外允许的本地文件根目录；默认根始终包含 DownloadsDir()。
	// 相对路径相对 LocalDataDir()，由装配层解析。
	AllowedLocalPaths []string `json:"allowed_local_paths,omitempty"`
	IgnoreCertErrors  bool     `json:"ignore_cert_errors,omitempty"` // 允许白名单内网忽略 HTTPS 证书错误
	ScreenshotDefault bool     `json:"screenshot_default,omitempty"` // 是否默认附带页面截图
	IdleTimeoutSec    int      `json:"idle_timeout_sec,omitempty"`   // 空闲自动关闭秒数，默认 300（60~3600）
	// ArtifactsDir 是失败产物根目录；空表示 LocalDataDir/browser-artifacts。
	// 相对路径相对 LocalDataDir，默认不会落在工作区（SPEC-027 AC-7）。
	ArtifactsDir string `json:"artifacts_dir,omitempty"`
	// ArtifactsRetentionDays 是失败产物保留天数；0 等价默认 3 天，负数表示不自动清理。
	ArtifactsRetentionDays int `json:"artifacts_retention_days,omitempty"`
}
