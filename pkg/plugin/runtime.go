package plugin

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultRuntimeTimeout 是单次运行时检测的总超时。
	DefaultRuntimeTimeout = 5 * time.Second
	runtimeOutputLimit    = 64 << 10
)

var runtimeVersionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)

// RuntimeStatus 是一个运行时要求的检测结果。
type RuntimeStatus struct {
	Command  string `json:"command"`
	Required string `json:"required,omitempty"`
	Found    bool   `json:"found"`
	Bundled  bool   `json:"bundled,omitempty"`
	Version  string `json:"version,omitempty"`
	Path     string `json:"path,omitempty"`
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
}

// RuntimeChecker 在单次安装/启用流程内缓存检测结果。
type RuntimeChecker struct {
	Timeout  time.Duration
	LookPath func(string) (string, error)
	// Run 执行 version 探测；测试可注入。
	Run func(ctx context.Context, executable string, args ...string) ([]byte, error)

	mu    sync.Mutex
	cache map[string]RuntimeStatus
}

// NewRuntimeChecker 返回使用系统 PATH 与真实进程的检测器。
func NewRuntimeChecker() *RuntimeChecker {
	return &RuntimeChecker{
		Timeout:  DefaultRuntimeTimeout,
		LookPath: exec.LookPath,
		Run:      runRuntimeVersion,
	}
}

// Check 检测一组运行时要求；baseDir 为空表示只做预览（不检查随包文件是否存在）。
func (c *RuntimeChecker) Check(reqs []RuntimeRequirement, baseDir string) []RuntimeStatus {
	if len(reqs) == 0 {
		return nil
	}
	if c == nil {
		c = NewRuntimeChecker()
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = make(map[string]RuntimeStatus)
	}
	c.mu.Unlock()

	out := make([]RuntimeStatus, 0, len(reqs))
	for _, req := range reqs {
		key := strings.TrimSpace(req.Command) + "\x00" + strings.TrimSpace(req.MinVersion) + "\x00" + baseDir
		c.mu.Lock()
		st, ok := c.cache[key]
		c.mu.Unlock()
		if !ok {
			st = c.checkOne(req, baseDir)
			c.mu.Lock()
			c.cache[key] = st
			c.mu.Unlock()
		}
		out = append(out, st)
	}
	return out
}

func (c *RuntimeChecker) checkOne(req RuntimeRequirement, baseDir string) RuntimeStatus {
	status := RuntimeStatus{Command: strings.TrimSpace(req.Command), Required: strings.TrimSpace(req.MinVersion)}
	cmd := status.Command
	if cmd == "" {
		status.Error = "运行时命令为空"
		return status
	}
	if filepath.IsAbs(cmd) || (len(cmd) >= 2 && cmd[1] == ':') {
		status.Error = "只允许 PATH 命令或插件内相对路径"
		return status
	}

	relative := strings.ContainsAny(cmd, `/\`)
	var executable string
	if relative {
		if baseDir == "" {
			if !safeRuntimeRelativePath(cmd) {
				status.Error = "随包运行时路径逃逸：" + cmd
				return status
			}
			status.Found = true
			status.Bundled = true
			status.OK = true
			status.Path = cmd
			return status
		}
		if err := ensureInside(baseDir, cmd); err != nil {
			status.Error = err.Error()
			return status
		}
		executable = filepath.Join(baseDir, filepath.FromSlash(cmd))
		st, err := os.Stat(executable)
		if err != nil || st.IsDir() {
			status.Error = "缺少随包运行时：" + cmd
			return status
		}
		status.Found = true
		status.Bundled = true
	} else {
		look := c.LookPath
		if look == nil {
			look = exec.LookPath
		}
		p, err := look(cmd)
		if err != nil {
			status.Error = "缺少运行时：" + cmd
			return status
		}
		executable = p
		status.Found = true
	}
	status.Path = executable

	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultRuntimeTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	run := c.Run
	if run == nil {
		run = runRuntimeVersion
	}

	var version semver
	haveVersion := false
	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		out, _ := run(ctx, executable, args...)
		if v, ok := parseRuntimeVersion(out); ok {
			version, haveVersion = v, true
			break
		}
		if ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		status.Error = fmt.Sprintf("运行时检测超时（>%s）：%s", timeout, cmd)
		return status
	}
	if haveVersion {
		status.Version = version.String()
	}

	if status.Required == "" {
		status.OK = true
		return status
	}
	minV, err := parseSemver(status.Required)
	if err != nil {
		status.Error = "min_version 不合法：" + status.Required
		return status
	}
	if !haveVersion {
		status.Error = fmt.Sprintf("无法解析运行时版本：%s（要求 >= %s）", cmd, status.Required)
		return status
	}
	if compareSemver(version, minV) < 0 {
		status.Error = fmt.Sprintf("运行时版本 %s 低于要求 %s：%s", version.String(), status.Required, cmd)
		return status
	}
	status.OK = true
	return status
}

// RuntimeIssues 返回所有未通过的运行时问题，保持输入顺序。
func RuntimeIssues(statuses []RuntimeStatus) []string {
	issues := make([]string, 0)
	for _, st := range statuses {
		if st.OK {
			continue
		}
		msg := st.Error
		if msg == "" {
			msg = "运行时不可用"
		}
		issues = append(issues, st.Command+"："+msg)
	}
	return issues
}

func parseRuntimeVersion(out []byte) (semver, bool) {
	m := runtimeVersionPattern.Find(out)
	if len(m) == 0 {
		return semver{}, false
	}
	v, err := parseSemver(string(m))
	if err != nil {
		return semver{}, false
	}
	return v, true
}

func safeRuntimeRelativePath(cmd string) bool {
	clean := path.Clean(strings.ReplaceAll(cmd, "\\", "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return false
	}
	return true
}

func runRuntimeVersion(ctx context.Context, executable string, args ...string) ([]byte, error) {
	exe := executable
	argv := append([]string(nil), args...)
	switch strings.ToLower(filepath.Ext(executable)) {
	case ".cmd", ".bat":
		// CreateProcess 不能直接执行批处理；用 cmd /c 且参数仍由 exec 逐个引用。
		exe = "cmd.exe"
		argv = append([]string{"/c", executable}, args...)
	}
	cmd := exec.CommandContext(ctx, exe, argv...)
	var buf limitedBuffer
	buf.limit = runtimeOutputLimit
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.Bytes(), err
}

type limitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	orig := len(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		b.limit = runtimeOutputLimit
	}
	remain := b.limit - b.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			p = p[:remain]
		}
		_, _ = b.buf.Write(p)
	}
	return orig, nil
}

func (b *limitedBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]byte, b.buf.Len())
	copy(out, b.buf.Bytes())
	return out
}
