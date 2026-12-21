package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// forbiddenRoots 系统关键目录，任何写操作一律拒绝。
// 首位是按 %SystemDrive%/%SystemRoot% 动态推断的根（缺省 c:）。
func forbiddenRoots() []string {
	sys := "c:"
	if r := strings.TrimSpace(getenv("SystemDrive")); r != "" {
		sys = strings.ToLower(strings.TrimSuffix(r, `\`))
	}
	return []string{
		sys + `\windows`, sys + `\program files`, sys + `\program files (x86)`,
		sys + `\programdata\microsoft`, sys + `\$recycle.bin`, sys + `\system volume information`,
		sys + `\boot`, sys + `\recovery`,
	}
}

var getenv = os.Getenv

// IsUNCPath 判断路径是否指向 UNC 网络共享。
// 访问 UNC 会在任何 Stat/ReadDir 之前触发 SMB 连接，可能泄露 NTLM 凭据，
// 因此所有文件工具都要先要求用户确认。\\?\C:\... 是长路径命名空间，不算 UNC；
// 只有 \\?\UNC\server\share 才是。
func IsUNCPath(p string) bool {
	p = strings.TrimSpace(p)
	up := strings.ToUpper(p)
	if strings.HasPrefix(up, `\\?\`) || strings.HasPrefix(up, `\??\`) {
		return strings.HasPrefix(up, `\\?\UNC\`) || strings.HasPrefix(up, `\??\UNC\`)
	}
	if strings.HasPrefix(up, `\\.\`) {
		return false
	}
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`)
}

// ResolvePath 把相对路径解析到工作目录下，并清理 . / .. 。
// 注意：清理只是规范化，并不阻止 ../ 跳出工作区，越界判断用 EscapesWorkDir。
func ResolvePath(workDir, p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"'`)
	if p == "" {
		return workDir
	}
	// 反斜杠只在 Windows 上是分隔符；非 Windows 下照抄会得到含 \ 的怪异文件名。
	if filepath.Separator == '\\' {
		p = strings.ReplaceAll(p, "/", `\`)
		if filepath.VolumeName(p) == "" && !strings.HasPrefix(p, `\`) {
			p = filepath.Join(workDir, p)
		}
	} else if !filepath.IsAbs(p) {
		p = filepath.Join(workDir, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// realPath 尽力把路径规范化为真实路径（解析 junction/符号链接）。
// 不存在的路径：逐级回退到存在的父目录解析后再拼接剩余部分，
// 保证“工作区内的不存在路径”判定仍然正确（写新建文件是常态）。
func realPath(p string) string {
	p = filepath.Clean(p)
	if rp, err := filepath.EvalSymlinks(p); err == nil {
		return rp
	}
	rest := []string{}
	cur := p
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return p // 到根都没解析出来，放弃
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
		cur = parent
		if rp, err := filepath.EvalSymlinks(cur); err == nil {
			r := rp
			for _, seg := range rest {
				r = filepath.Join(r, seg)
			}
			return filepath.Clean(r)
		}
	}
}

// EscapesWorkDir 判断 resolved 是否落在工作目录之外。
// workDir 为空视为不限制；不同盘符（filepath.Rel 报错）按越界处理。
// 两端都做一次 junction/符号链接解析——工作区里放一个 junction 指向 C:\Windows
// 再写 j\evil.dll，纯词法判断会放行（见 tools 审计 TL-P0-4）。
func EscapesWorkDir(workDir, resolved string) bool {
	if strings.TrimSpace(workDir) == "" || strings.TrimSpace(resolved) == "" {
		return false
	}
	r := resolved
	if !filepath.IsAbs(r) {
		// 相对路径一律相对工作区解析（此前按进程 CWD 解析，判定基错了）
		r = filepath.Join(workDir, r)
	}
	w, err1 := filepath.Abs(workDir)
	r, err2 := filepath.Abs(r)
	if err1 != nil || err2 != nil {
		return false
	}
	w, r = realPath(w), realPath(r)
	if runtime.GOOS == "windows" {
		w, r = strings.ToLower(w), strings.ToLower(r)
	}
	rel, err := filepath.Rel(w, r)
	if err != nil {
		return true
	}
	if rel == "." {
		return false
	}
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// IsForbiddenPath 判断路径是否落在系统保护目录内。
// 先剥掉 \\?\ 与 \\.\ 这类设备前缀（字面前缀匹配的老后门），
// 再做 junction/符号链接解析（工作区里放一个 junction 指向 C:\Windows，
// 纯字面比较挡不住），最后按前缀比较。
func IsForbiddenPath(p string) bool {
	p = strings.TrimSpace(p)
	for _, pre := range []string{`\\?\`, `\\.\`} {
		if strings.HasPrefix(strings.ToLower(p), strings.ToLower(pre)) {
			p = p[len(pre):]
			break
		}
	}
	if strings.TrimSpace(p) == "" {
		return false
	}
	real := realPath(filepath.Clean(p))
	low := strings.ToLower(real)
	for _, root := range forbiddenRoots() {
		if low == root || strings.HasPrefix(low, root+`\`) {
			return true
		}
	}
	return false
}

// LooksLikeWrite 判断工具名是否属于写类操作（用于 UI 展示"写入"标记）。
func LooksLikeWrite(tool string) bool {
	switch tool {
	case "write_file", "edit_file", "apply_patch", "run_command", "delete_path", "move_path":
		return true
	}
	return false
}

// HumanSize 把字节数格式化为人类可读。
func HumanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return itoa(n) + " B"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(n)
	i := -1
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return trimFloat(v) + " " + units[i]
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func trimFloat(v float64) string {
	s := ""
	// 保留一位小数，避免引入 strconv 之外的依赖差异
	whole := int64(v)
	frac := int64((v - float64(whole)) * 10)
	if frac == 0 {
		s = itoa(whole)
	} else {
		s = itoa(whole) + "." + itoa(frac)
	}
	return s
}
