package core

import (
	"regexp"
	"strings"
)

// 日志/诊断/崩溃报告的统一脱敏。
// 只处理常见凭据形态（已知前缀、Bearer/Authorization、key=value / JSON 字段、URL userinfo），
// 不是数据防泄漏系统：不要把未知格式的密钥写进日志。
var (
	redactURLUserinfo = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s?#]*@`)
	redactBearer      = regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	redactKnownTokens = []*regexp.Regexp{
		regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{12,}`),
		regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{12,}`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}`),
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{16,}`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`),
	}
	redactJSONSecret = regexp.MustCompile(`(?i)("(?:api[_-]?key|apikey|access[_-]?token|refresh[_-]?token|auth[_-]?token|token|secret|client[_-]?secret|password|passwd|pwd|authorization|cookie)"\s*:\s*)"[^"]*"`)
	redactKVSecret   = regexp.MustCompile(`(?i)\b(api[_-]?key|apikey|access[_-]?token|refresh[_-]?token|auth[_-]?token|token|secret|client[_-]?secret|password|passwd|pwd|authorization|cookie|credential)(\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;&]+)`)
)

var redactKeywords = []string{
	"token", "key", "secret", "password", "passwd", "pwd", "credential",
	"authorization", "cookie", "bearer", "sk-", "ghp_", "gho_", "ghs_", "ghr_",
	"github_pat_", "xox", "akia", "aiza", "eyj", "://",
}

// RedactText 返回把常见凭据替换为 *** 的文本副本。
func RedactText(s string) string {
	if s == "" {
		return s
	}
	lower := strings.ToLower(s)
	suspicious := false
	for _, kw := range redactKeywords {
		if strings.Contains(lower, kw) {
			suspicious = true
			break
		}
	}
	if !suspicious {
		return s
	}
	s = redactURLUserinfo.ReplaceAllString(s, "${1}***@")
	s = redactBearer.ReplaceAllString(s, "${1}***")
	for _, re := range redactKnownTokens {
		s = re.ReplaceAllString(s, "***")
	}
	s = redactJSONSecret.ReplaceAllString(s, `${1}"***"`)
	s = redactKVSecret.ReplaceAllString(s, "${1}${2}***")
	return s
}
