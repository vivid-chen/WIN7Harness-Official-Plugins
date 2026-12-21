package plugin

import (
	"sort"
	"time"
)

// ServiceSpec 描述宿主内置的一类插件服务。
//
// 插件在清单 provides 里声明服务名，并通过固定的 MCP 工具提供能力；宿主以本
// 结构定义的工具名、超时和敏感级别进行路由与校验。provides 只是展示与安装时
// 的提示，真正调用前仍以插件 tools/list 的实际工具为准。
type ServiceSpec struct {
	Name      string        // 服务名，如 audio.transcribe
	Tool      string        // 插件必须暴露的 MCP 工具名
	Timeout   time.Duration // 单次调用超时
	Sensitive bool          // 接触用户敏感数据（录音、密钥等）
	Summary   string        // 设置页/市场展示的一句话说明
}

// AudioTranscribe 是语音转文字服务：插件接收一段音频，返回文本。
var AudioTranscribe = ServiceSpec{
	Name:      "audio.transcribe",
	Tool:      "asr.transcribe",
	Timeout:   2 * time.Minute,
	Sensitive: true,
	Summary:   "把一段音频转成文字",
}

var serviceRegistry = map[string]ServiceSpec{
	AudioTranscribe.Name: AudioTranscribe,
}

// LookupService 按服务名查找宿主内置契约。
func LookupService(name string) (ServiceSpec, bool) {
	s, ok := serviceRegistry[name]
	return s, ok
}

// ServiceNames 返回全部已定义服务名（测试与 UI 用）。
func ServiceNames() []string {
	out := make([]string, 0, len(serviceRegistry))
	for name := range serviceRegistry {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
