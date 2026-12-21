package core

import "errors"

var errEmptyDir = errors.New("目录路径为空")

// Version 是应用版本号，同时用于配置迁移判断。
const Version = "1.0.0"

// PresetVersion 是接入预设的版本号。v3 起不再内置任何模型名：
// 应用只认识 OpenAI 兼容协议，模型 ID 由用户填写或从端点 /models 动态拉取。
const PresetVersion = 3

// OpenCodeGoBaseURL 是 OpenCode Go / Go Plus 套餐的 OpenAI 兼容端点。
// 订阅后从 opencode.ai/console 复制 API Key 即可，模型 ID 用控制台里的
// 原始 ID；从 OpenCode 配置里粘来的 "opencode-go/xxx" 会在客户端自动去掉前缀。
const OpenCodeGoBaseURL = "https://opencode.ai/zen/go/v1"

// AppName 用于窗口标题、数据目录、日志等。
const AppName = "WIN7 Harness"
