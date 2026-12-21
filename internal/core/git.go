package core

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
)

// GitRun 在工作目录 dir 执行一条 git 命令，返回合并后的标准输出。
// 用于 /diff、/commit 等本地版本管理操作，不经过模型。
func GitRun(dir string, args ...string) (string, error) {
	return GitRunContext(context.Background(), dir, args...)
}

// GitRunContext 与 GitRun 相同，但允许调用方用 ctx 取消 git 子进程。
// 新增代码优先用它；旧调用点保持 GitRun 兼容。
func GitRunContext(ctx context.Context, dir string, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	hideWindow(cmd)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	res := out.String()
	if errb.Len() > 0 {
		if res != "" && !strings.HasSuffix(res, "\n") {
			res += "\n"
		}
		res += errb.String()
	}
	return res, err
}

// GitAvailable 判断当前机器是否装了 git。
func GitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}
