package plugin

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Stage 标识插件操作失败的阶段，供 UI 与测试稳定判断。
type Stage string

const (
	StageDownload Stage = "download"
	StageVerify   Stage = "verify"
	StageExtract  Stage = "extract"
	StageInstall  Stage = "install"
	StageDeps     Stage = "deps"
	StageRuntime  Stage = "runtime"
	StageConfig   Stage = "config"
	StageStart    Stage = "start"
)

// Error 是插件链路的结构化错误。
type Error struct {
	Stage    Stage
	PluginID string
	Version  string
	Op       string
	Err      error
}

func (e *Error) Error() string {
	msg := StageMessage(e.Stage)
	if msg == "" {
		msg = "插件操作失败"
	}
	if e.PluginID != "" {
		msg += "：" + e.PluginID
		if e.Version != "" {
			msg += " v" + e.Version
		}
	}
	if e.Op != "" {
		msg += "（" + e.Op + "）"
	}
	if e.Err != nil {
		detail := RedactText(Tail(e.Err.Error(), 2048))
		if detail != "" {
			msg += "：" + detail
		}
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// Is 允许 errors.Is(err, &Error{Stage: StageVerify}) 按阶段匹配。
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	if t.Stage != "" && t.Stage != e.Stage {
		return false
	}
	if t.PluginID != "" && t.PluginID != e.PluginID {
		return false
	}
	return true
}

// NewError 包装错误；已有阶段错误时保持原阶段，避免重复包装。
func NewError(stage Stage, id, version, op string, err error) error {
	if err == nil {
		return nil
	}
	var existing *Error
	if errors.As(err, &existing) {
		return err
	}
	return &Error{
		Stage: stage, PluginID: strings.TrimSpace(id), Version: strings.TrimSpace(version),
		Op: op, Err: err,
	}
}

// StageOf 返回错误链里的阶段；没有阶段时返回空串。
func StageOf(err error) Stage {
	var e *Error
	if errors.As(err, &e) {
		return e.Stage
	}
	return ""
}

// StageMessage 返回阶段稳定的中文文案。
func StageMessage(stage Stage) string {
	switch stage {
	case StageDownload:
		return "插件下载失败"
	case StageVerify:
		return "插件包校验失败"
	case StageExtract:
		return "插件包解压失败"
	case StageInstall:
		return "插件安装失败"
	case StageDeps:
		return "插件依赖不满足"
	case StageRuntime:
		return "插件运行时检测失败"
	case StageConfig:
		return "插件保存配置失败"
	case StageStart:
		return "插件启动失败"
	default:
		return "插件操作失败"
	}
}

// Recover 把 panic 转成阶段错误；用法：defer Recover(..., &err)。
func Recover(stage Stage, id, version, op string, errp *error) {
	if r := recover(); r != nil {
		*errp = NewError(stage, id, version, op, fmt.Errorf("panic: %v", r))
	}
}

func stageOr(err error, stage Stage, id, version, op string) error {
	if err == nil {
		return nil
	}
	return NewError(stage, id, version, op, err)
}

var (
	urlPattern       = regexp.MustCompile(`https?://[^\s"'<>]+`)
	sensitivePattern = regexp.MustCompile(`(?i)((?:token|key|secret|password|passwd|sig|signature)\s*[=:]\s*)[^&\s;]+`)
)

// RedactText 脱敏 URL query token 与常见的 key=value 敏感字段。
func RedactText(s string) string {
	s = urlPattern.ReplaceAllStringFunc(s, RedactURL)
	return sensitivePattern.ReplaceAllString(s, "$1***")
}

// RedactURL 只保留 URL 结构，敏感 query 值替换为 ***。
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	q := u.Query()
	changed := false
	for k := range q {
		if redactKey(k) {
			q.Set(k, "***")
			changed = true
		}
	}
	if changed {
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func redactKey(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	for _, w := range []string{"token", "key", "secret", "password", "passwd", "sig", "signature"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// Tail 保留末尾 max 个字符，避免错误里塞入大段 stderr。
func Tail(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return "…" + string(r[len(r)-max:])
}
