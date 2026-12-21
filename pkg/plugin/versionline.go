package plugin

// legacyAppMajor 是 1.0.0 版本收敛前的旧版本线。
//
// 官方索引与已发布的插件包仍可能写着 min_app_version 3.x，而这些索引是离线
// 签名的，不能为了改版本号重新签名。1.0.0 是 3.7.0 的直接后继，包含旧版本线的
// 全部插件 API，因此把 1.x 视为满足 3.x 的最低版本要求。3.x 插件全部下架后可删除。
const legacyAppMajor = 3

// AppVersionSatisfies 报告当前 Harness 版本是否满足插件要求的最低版本。
func AppVersionSatisfies(current, minApp string) bool {
	cur, err := parseSemver(current)
	if err != nil {
		// 开发构建的 Version 可能是 dev，不做硬性拦截。
		return true
	}
	min, err := parseSemver(minApp)
	if err != nil {
		return false
	}
	if cur.major == 1 && min.major == legacyAppMajor {
		return true
	}
	return compareSemver(cur, min) >= 0
}
