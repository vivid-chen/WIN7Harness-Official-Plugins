package plugin

import "strings"

// PermissionInfo 是提供给 UI 的权限说明，避免前后端各写一份文案。
type PermissionInfo struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Desc  string `json:"desc"`
}

var permissionInfo = map[string]PermissionInfo{
	"process.exec": {Code: "process.exec", Label: "可运行本地程序", Desc: "插件会启动自己的进程来提供工具。"},
	"fs.read":      {Code: "fs.read", Label: "可读取工作区文件", Desc: "插件可能读取工作区中的文件内容。"},
	"fs.write":     {Code: "fs.write", Label: "可修改工作区文件", Desc: "插件可能创建、修改或删除工作区文件。"},
	"net.http":     {Code: "net.http", Label: "可访问网络", Desc: "插件可能向外部地址发起网络请求。"},
	"env.read":     {Code: "env.read", Label: "可读取环境变量", Desc: "插件可能读取当前用户的环境变量。"},
}

// PermissionInfos 按清单顺序返回权限说明；未知权限只可能来自旧配置，仍原样展示。
func PermissionInfos(codes []string) []PermissionInfo {
	out := make([]PermissionInfo, 0, len(codes))
	seen := map[string]bool{}
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		if info, ok := permissionInfo[code]; ok {
			out = append(out, info)
			continue
		}
		out = append(out, PermissionInfo{Code: code, Label: code, Desc: "未知权限，请谨慎安装。"})
	}
	return out
}

// PermissionSummary 返回一句可直接展示的权限摘要。
func PermissionSummary(codes []string) string {
	infos := PermissionInfos(codes)
	if len(infos) == 0 {
		return "未声明额外权限"
	}
	labels := make([]string, 0, len(infos))
	for _, info := range infos {
		labels = append(labels, info.Label)
	}
	return strings.Join(labels, "、")
}

// SandboxWarning 是安装/启用确认中必须出现的边界说明。
const SandboxWarning = "插件以当前用户权限运行，不是沙箱；权限声明只是告知，不会阻止插件执行其他操作。"

// RedactedEnv 对形似密钥的环境变量值打码；日志只应使用该函数的输出。
func RedactedEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, "***")
			continue
		}
		upper := strings.ToUpper(strings.TrimSpace(k))
		if looksSensitiveKey(upper) {
			out = append(out, strings.TrimSpace(k)+"=***")
			continue
		}
		out = append(out, strings.TrimSpace(k)+"="+v)
	}
	return out
}

func looksSensitiveKey(upper string) bool {
	for _, w := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL"} {
		if strings.Contains(upper, w) {
			return true
		}
	}
	return false
}
