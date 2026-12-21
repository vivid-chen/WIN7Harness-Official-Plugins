package core

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ParseVersion 解析 x.y.z[-pre]，允许前缀 v。
func ParseVersion(s string) (int, int, int, string, error) {
	raw := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "v"))
	if raw == "" {
		return 0, 0, 0, "", errors.New("版本号为空")
	}
	pre := ""
	if i := strings.IndexAny(raw, "-+"); i >= 0 {
		pre = raw[i+1:]
		raw = raw[:i]
	}
	parts := strings.Split(raw, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, "", fmt.Errorf("版本号应形如 1.27.0，收到 %q", s)
	}
	nums := [3]int{}
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || v < 0 {
			return 0, 0, 0, "", fmt.Errorf("版本号含非数字段：%q", s)
		}
		nums[i] = v
	}
	return nums[0], nums[1], nums[2], pre, nil
}

// CompareVersion 比较两个版本号：a>b 返回 1，相等 0，a<b 返回 -1。
// 预发布版本（带 -beta 之类）排在正式版之前，与常见语义一致。
func CompareVersion(a, b string) (int, error) {
	a1, a2, a3, apre, err := ParseVersion(a)
	if err != nil {
		return 0, err
	}
	b1, b2, b3, bpre, err := ParseVersion(b)
	if err != nil {
		return 0, err
	}
	cmp := func(x, y int) int {
		switch {
		case x > y:
			return 1
		case x < y:
			return -1
		}
		return 0
	}
	if c := cmp(a1, b1); c != 0 {
		return c, nil
	}
	if c := cmp(a2, b2); c != 0 {
		return c, nil
	}
	if c := cmp(a3, b3); c != 0 {
		return c, nil
	}
	switch {
	case apre == bpre:
		return 0, nil
	case apre == "":
		return 1, nil // 正式版 > 预发布
	case bpre == "":
		return -1, nil
	default:
		return comparePrerelease(apre, bpre), nil
	}
}

// comparePrerelease 按 semver 预发布比较：按 "." 分段逐段比较，
// 纯数字段按数值比较（beta.10 > beta.2），含字母段按字典序；
// 数字段恒小于字母段（1 < alpha，见 semver.org §11.4.2）。
func comparePrerelease(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		ax, bx := as[i], bs[i]
		an, aerr := strconv.Atoi(ax)
		bn, berr := strconv.Atoi(bx)
		switch {
		case aerr == nil && berr == nil:
			if an != bn {
				if an > bn {
					return 1
				}
				return -1
			}
		case aerr == nil:
			return -1 // 数字段 < 字母段
		case berr == nil:
			return 1
		default:
			if c := strings.Compare(ax, bx); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(as) > len(bs):
		return 1
	case len(as) < len(bs):
		return -1
	}
	return 0
}
