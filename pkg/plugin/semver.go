package plugin

import (
	"fmt"
	"strconv"
	"strings"
)

// semver 是插件清单与依赖范围使用的最小 SemVer 实现。
// 只处理数字版本与常见范围，不引入第三方依赖，保证 Win7/Go 1.20 可用。
type semver struct {
	major, minor, patch int
}

func parseSemver(raw string) (semver, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if s == "" {
		return semver{}, fmt.Errorf("版本为空")
	}
	// 去掉预发布与构建元数据：1.2.3-beta+meta → 1.2.3
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return semver{}, fmt.Errorf("版本格式不合法：%s", raw)
	}
	nums := make([]int, 3)
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			return semver{}, fmt.Errorf("版本格式不合法：%s", raw)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, fmt.Errorf("版本格式不合法：%s", raw)
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2]}, nil
}

func (v semver) String() string {
	return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		return cmpInt(a.major, b.major)
	}
	if a.minor != b.minor {
		return cmpInt(a.minor, b.minor)
	}
	return cmpInt(a.patch, b.patch)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// matchesRange 判断版本是否满足依赖范围。
// 支持：*、精确版本、^、~、>=、<=、>、<，以及空格/逗号分隔的多个条件（AND）。
func matchesRange(version, rawRange string) bool {
	v, err := parseSemver(version)
	if err != nil {
		return false
	}
	rangeText := strings.TrimSpace(rawRange)
	if rangeText == "" || rangeText == "*" {
		return true
	}
	// 逗号等价于空格。
	rangeText = strings.ReplaceAll(rangeText, ",", " ")
	fields := strings.Fields(rangeText)
	if len(fields) == 0 {
		return true
	}
	for _, f := range fields {
		if !matchesOne(v, f) {
			return false
		}
	}
	return true
}

func matchesOne(v semver, cond string) bool {
	cond = strings.TrimSpace(cond)
	if cond == "" || cond == "*" {
		return true
	}
	switch {
	case strings.HasPrefix(cond, "^"):
		base, err := parseSemver(cond[1:])
		if err != nil {
			return false
		}
		if compareSemver(v, base) < 0 {
			return false
		}
		if base.major > 0 {
			return v.major == base.major
		}
		if base.minor > 0 {
			return v.major == 0 && v.minor == base.minor
		}
		return v.major == 0 && v.minor == 0 && v.patch == base.patch
	case strings.HasPrefix(cond, "~"):
		base, err := parseSemver(cond[1:])
		if err != nil {
			return false
		}
		if compareSemver(v, base) < 0 {
			return false
		}
		return v.major == base.major && v.minor == base.minor
	case strings.HasPrefix(cond, ">="):
		base, err := parseSemver(cond[2:])
		return err == nil && compareSemver(v, base) >= 0
	case strings.HasPrefix(cond, "<="):
		base, err := parseSemver(cond[2:])
		return err == nil && compareSemver(v, base) <= 0
	case strings.HasPrefix(cond, ">"):
		base, err := parseSemver(cond[1:])
		return err == nil && compareSemver(v, base) > 0
	case strings.HasPrefix(cond, "<"):
		base, err := parseSemver(cond[1:])
		return err == nil && compareSemver(v, base) < 0
	default:
		// 精确版本；允许 1.2 这类省略写法按前缀匹配。
		base, err := parseSemver(cond)
		if err != nil {
			return false
		}
		if strings.Count(strings.TrimPrefix(strings.TrimPrefix(cond, "v"), "V"), ".") < 2 {
			return v.major == base.major && v.minor == base.minor
		}
		return compareSemver(v, base) == 0
	}
}

// isValidRange 只做语法检查，供清单校验使用。
func isValidRange(raw string) bool {
	r := strings.TrimSpace(raw)
	if r == "" || r == "*" {
		return true
	}
	for _, f := range strings.Fields(strings.ReplaceAll(r, ",", " ")) {
		f = strings.TrimPrefix(f, "^")
		f = strings.TrimPrefix(f, "~")
		f = strings.TrimPrefix(f, ">=")
		f = strings.TrimPrefix(f, "<=")
		f = strings.TrimPrefix(f, ">")
		f = strings.TrimPrefix(f, "<")
		if _, err := parseSemver(f); err != nil {
			return false
		}
	}
	return true
}
