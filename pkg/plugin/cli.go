package plugin

import (
	"fmt"
	"io"
	"strings"

	"win7harness/internal/core"
)

// RunCLI 是插件管理命令行入口，供 win7harness.exe plugin 与控制台版 pluginctl 共用。
// 返回进程退出码；cfg 由调用方加载。
func RunCLI(args []string, cfg *core.Config, out, errOut io.Writer) int {
	usage := func() {
		fmt.Fprintln(errOut, `用法：pluginctl <命令>

  list                    列出已安装插件
  install <zip>           安装本地插件包（默认禁用）
  enable <id>             启用插件
  disable <id>            禁用插件
  uninstall <id>          卸载插件
  rollback <id>           回滚到上一版本
  check <id>              检查依赖与来源

提示：先退出正在运行的界面，避免配置和插件目录被同时占用。`)
	}
	if len(args) == 0 {
		usage()
		return 2
	}
	if cfg == nil {
		fmt.Fprintln(errOut, "配置未加载")
		return 1
	}
	if err := core.EnsureDirs(cfg); err != nil {
		fmt.Fprintln(errOut, "创建数据目录失败：", err)
		return 1
	}
	save := func(c *core.Config) error { return c.Save() }
	needID := func() (string, bool) {
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			fmt.Fprintln(errOut, "缺少插件 ID")
			return "", false
		}
		return strings.TrimSpace(args[1]), true
	}

	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "list":
		if len(cfg.Plugins) == 0 {
			fmt.Fprintln(out, "没有已安装插件。")
			return 0
		}
		for _, p := range cfg.Plugins {
			state := "禁用"
			if p.Enabled {
				state = "启用"
			}
			verified := "未验证来源"
			if p.Verified {
				verified = "清单已签名"
			}
			fmt.Fprintf(out, "%s %s  %s  source=%s  %s  index=%s\n",
				p.ID, p.Version, state, p.Source, verified, p.IndexURL)
		}
		return 0
	case "install":
		if len(args) < 2 {
			fmt.Fprintln(errOut, "缺少插件 ZIP 路径")
			return 2
		}
		inst, err := InstallLocalWithOptions(args[1], InstallOptions{Source: "local"}, cfg, save)
		if err != nil {
			fmt.Fprintln(errOut, "安装失败：", err)
			return 1
		}
		fmt.Fprintf(out, "已安装 %s %s（默认禁用），目录：%s\n", inst.Manifest.ID, inst.Manifest.Version, inst.Dir)
		return 0
	case "enable", "disable":
		id, ok := needID()
		if !ok {
			return 2
		}
		enabled := strings.EqualFold(args[0], "enable")
		if err := SetEnabled(cfg, id, enabled, save); err != nil {
			fmt.Fprintln(errOut, "操作失败：", err)
			return 1
		}
		if enabled {
			fmt.Fprintln(out, "已启用", id)
		} else {
			fmt.Fprintln(out, "已禁用", id)
		}
		return 0
	case "uninstall":
		id, ok := needID()
		if !ok {
			return 2
		}
		if err := Uninstall(cfg, id, save); err != nil {
			fmt.Fprintln(errOut, "卸载失败：", err)
			return 1
		}
		fmt.Fprintln(out, "已卸载", id)
		return 0
	case "rollback":
		id, ok := needID()
		if !ok {
			return 2
		}
		inst, err := Rollback(cfg, id, save)
		if err != nil {
			fmt.Fprintln(errOut, "回滚失败：", err)
			return 1
		}
		fmt.Fprintf(out, "已回滚 %s 到 %s\n", id, inst.Manifest.Version)
		return 0
	case "check":
		id, ok := needID()
		if !ok {
			return 2
		}
		if _, found := Find(cfg, id); !found {
			fmt.Fprintln(errOut, "插件未安装：", id)
			return 1
		}
		issues := CheckDependencies(cfg, id)
		if len(issues) == 0 {
			fmt.Fprintln(out, "依赖与来源检查通过：", id)
			return 0
		}
		for _, issue := range issues {
			fmt.Fprintln(out, "问题：", issue)
		}
		return 1
	default:
		usage()
		return 2
	}
}
