// Command registryserve runs the minimal official plugin registry backend.
// Index signing stays offline: approved packages are published to the download
// directory and recorded in pending.json; run cmd/registryadmin to sign.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"win7harness/internal/registryservice"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8092", "监听地址")
	dataDir := flag.String("data", "registry-data", "数据库、隔离区、审计数据目录")
	publicDir := flag.String("public", "registry", "公开索引与插件目录")
	publicURL := flag.String("public-url", "", "公开下载根地址（写入 pending.json）")
	adminToken := flag.String("admin-token", "", "开发/维护者 Bearer token（生产请用 OAuth）")
	maintainers := flag.String("maintainers", "", "逗号分隔的 GitHub 维护者登录名")
	githubID := flag.String("github-client-id", "", "GitHub OAuth Client ID")
	githubSecret := flag.String("github-client-secret", "", "GitHub OAuth Client Secret")
	baseURL := flag.String("base-url", "http://127.0.0.1:8092", "对外访问根地址（OAuth 回调）")
	rateLimit := flag.Int("rate-limit", 120, "每个 IP 每分钟请求上限；0 关闭")
	backup := flag.String("backup", "", "只做备份：把数据库与公开目录写到该 ZIP 后退出")
	restore := flag.String("restore", "", "只做恢复：从该 ZIP 恢复到 -data/-public 后退出")
	scannerExe := flag.String("scanner-exe", "", "可选扫描程序；非零退出码拒绝上传")
	scannerArgs := flag.String("scanner-args", "%FILE%", "扫描参数，%FILE% 替换为 ZIP 路径")
	requiredApprovals := flag.Int("required-approvals", 1, "发布前需要的最少维护者批准数")
	reviewSLA := flag.Duration("review-sla", 0, "首次审核目标时长，例如 168h；0 表示不计算")
	flag.Parse()

	// 优先用环境变量，避免 client secret 出现在命令行历史和进程列表里。
	if strings.TrimSpace(*githubID) == "" {
		*githubID = strings.TrimSpace(os.Getenv("GITHUB_CLIENT_ID"))
	}
	if strings.TrimSpace(*githubSecret) == "" {
		*githubSecret = strings.TrimSpace(os.Getenv("GITHUB_CLIENT_SECRET"))
	}

	if *backup != "" {
		if err := registryservice.Backup(*dataDir, *publicDir, *backup); err != nil {
			log.Fatal(err)
		}
		log.Printf("backup written: %s", *backup)
		return
	}
	if *restore != "" {
		if err := registryservice.Restore(*restore, *dataDir, *publicDir); err != nil {
			log.Fatal(err)
		}
		log.Printf("restored: %s", *restore)
		return
	}

	var list []string
	for _, m := range strings.Split(*maintainers, ",") {
		if m = strings.TrimSpace(m); m != "" {
			list = append(list, m)
		}
	}
	var scan func(string) error
	if strings.TrimSpace(*scannerExe) != "" {
		exe := *scannerExe
		argList := strings.Fields(*scannerArgs)
		scan = func(path string) error {
			args := make([]string, 0, len(argList)+1)
			replaced := false
			for _, a := range argList {
				if strings.Contains(a, "%FILE%") {
					a = strings.ReplaceAll(a, "%FILE%", path)
					replaced = true
				}
				args = append(args, a)
			}
			if !replaced {
				args = append(args, path)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, exe, args...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%v：%s", err, strings.TrimSpace(string(out)))
			}
			return nil
		}
	}
	svc, err := registryservice.New(registryservice.Options{
		DataDir: *dataDir, PublicDir: *publicDir, PublicURL: *publicURL,
		AdminToken: *adminToken, Maintainers: list,
		GitHubID: *githubID, GitHubSecret: *githubSecret, BaseURL: *baseURL,
		RateLimit: *rateLimit, Scan: scan, RequiredApprovals: *requiredApprovals,
		ReviewSLA: *reviewSLA,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer svc.Close()
	srv := &http.Server{
		Addr:              *addr,
		Handler:           svc.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
	}
	log.Printf("registry service on http://%s (public=%s data=%s)", *addr, *publicDir, *dataDir)
	log.Fatal(srv.ListenAndServe())
}
