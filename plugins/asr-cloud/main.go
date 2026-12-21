// Command asr-cloud 是一个 MCP stdio 插件：
// 调 OpenAI 兼容的 /audio/transcriptions 接口，把 WAV 录音转成文字。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	pluginName    = "asr-cloud"
	maxAudioBytes = 8 << 20
	defaultBase   = "https://api.siliconflow.cn/v1"
	defaultModel  = "FunAudioLLM/SenseVoiceSmall"
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		resp := handle(req)
		if resp == nil {
			continue
		}
		b, err := json.Marshal(resp)
		if err != nil {
			continue
		}
		if _, err := out.Write(append(b, '\n')); err != nil {
			return
		}
		_ = out.Flush()
	}
}

func handle(req request) *response {
	switch req.Method {
	case "initialize":
		return result(req, map[string]interface{}{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
			"serverInfo":      map[string]string{"name": pluginName, "version": "0.1.0"},
		})
	case "notifications/initialized":
		return nil
	case "tools/list":
		return result(req, map[string]interface{}{"tools": toolDefs()})
	case "tools/call":
		return callTool(req)
	case "ping":
		return result(req, map[string]interface{}{})
	default:
		if len(req.ID) > 0 && string(req.ID) != "null" {
			return rpcFail(req, -32601, "method not found")
		}
		return nil
	}
}

func toolDefs() []map[string]interface{} {
	return []map[string]interface{}{
		{
			"name":        "asr.transcribe",
			"description": "把一段 WAV 录音转成文字（中文）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"audio_path":  map[string]string{"type": "string", "description": "WAV 文件绝对路径"},
					"language":    map[string]string{"type": "string", "description": "语言，默认 zh"},
					"format":      map[string]string{"type": "string", "description": "音频格式，目前只支持 wav"},
					"sample_rate": map[string]interface{}{"type": "integer", "description": "采样率，建议 16000"},
				},
				"required": []string{"audio_path"},
			},
		},
	}
}

func callTool(req request) (resp *response) {
	var params struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return rpcFail(req, -32602, "invalid params")
	}
	defer func() {
		if r := recover(); r != nil {
			resp = toolError(req, fmt.Sprintf("处理 %s 时发生内部错误：%v", params.Name, r))
		}
	}()
	var out string
	var err error
	switch params.Name {
	case "asr.transcribe":
		out, err = transcribe(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

type settings struct {
	BaseURL string
	APIKey  string
	Model   string
}

// loadSettings 优先读宿主注入的配置文件，其次读开发环境变量。
func loadSettings() settings {
	s := settings{BaseURL: defaultBase, Model: defaultModel}
	if p := strings.TrimSpace(os.Getenv("WIN7H_PLUGIN_CONFIG")); p != "" {
		if data, err := os.ReadFile(p); err == nil {
			var m map[string]string
			if json.Unmarshal(data, &m) == nil {
				if v := strings.TrimSpace(m["base_url"]); v != "" {
					s.BaseURL = v
				}
				if v := strings.TrimSpace(m["api_key"]); v != "" {
					s.APIKey = v
				}
				if v := strings.TrimSpace(m["model"]); v != "" {
					s.Model = v
				}
			}
		}
	}
	if v := strings.TrimSpace(os.Getenv("ASR_BASE_URL")); v != "" {
		s.BaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("ASR_API_KEY")); v != "" {
		s.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("ASR_MODEL")); v != "" {
		s.Model = v
	}
	s.BaseURL = strings.TrimRight(s.BaseURL, "/")
	return s
}

func transcribe(a map[string]interface{}) (string, error) {
	cfg := loadSettings()
	if cfg.APIKey == "" {
		return "", errors.New("尚未配置 API Key：请在扩展页的插件设置里填写")
	}
	raw := strings.TrimSpace(argString(a, "audio_path"))
	if raw == "" {
		return "", errors.New("audio_path 不能为空")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("读取音频失败：%v", err)
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("不是普通文件：%s", abs)
	}
	if st.Size() > maxAudioBytes {
		return "", fmt.Errorf("音频超过 %d MB", maxAudioBytes>>20)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("读取音频失败：%v", err)
	}
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return "", errors.New("只支持 WAV 音频")
	}
	lang := strings.TrimSpace(argString(a, "language"))
	if lang == "" {
		lang = "zh"
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "audio.wav")
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", err
	}
	_ = mw.WriteField("model", cfg.Model)
	_ = mw.WriteField("language", lang)
	if err := mw.Close(); err != nil {
		return "", err
	}

	u := cfg.BaseURL
	if !strings.HasSuffix(u, "/audio/transcriptions") {
		u += "/audio/transcriptions"
	}
	req, err := http.NewRequest(http.MethodPost, u, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("User-Agent", "WIN7Harness-ASR/0.1.0")

	client := &http.Client{Timeout: 90 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("请求转写服务失败：%v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("转写服务返回 HTTP %d：%s", resp.StatusCode, clipText(string(body), 300))
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &out); err == nil && strings.TrimSpace(out.Text) != "" {
		return strings.TrimSpace(out.Text), nil
	}
	// 有的端点直接返回纯文本。
	if t := strings.TrimSpace(string(body)); t != "" && !strings.HasPrefix(t, "{") {
		return t, nil
	}
	return "", errors.New("转写服务没有返回文本")
}

func clipText(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func argString(a map[string]interface{}, key string) string {
	v, _ := a[key].(string)
	return strings.TrimSpace(v)
}

func result(req request, v interface{}) *response {
	return &response{JSONRPC: "2.0", ID: req.ID, Result: v}
}

func rpcFail(req request, code int, msg string) *response {
	return &response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: code, Message: msg}}
}

func toolOK(req request, text string) *response {
	return result(req, map[string]interface{}{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": false,
	})
}

func toolError(req request, text string) *response {
	return result(req, map[string]interface{}{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": true,
	})
}
