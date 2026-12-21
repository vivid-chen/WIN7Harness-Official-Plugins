// Command asr-vosk 是一个 MCP stdio 插件：用本地 Vosk 模型做中文语音转写。
//
// 由于纯 Go 无法在 amd64 上向 C 函数传递 float 参数，本插件固定构建为 386
// （Win7 x86 原生运行，Win7 x64 通过 WOW64 运行），使用 Vosk 的 win32 DLL。
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	pluginName    = "asr-vosk"
	maxAudioBytes = 8 << 20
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
			"description": "用本地 Vosk 模型把一段 WAV 录音转成中文文字。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"audio_path":  map[string]string{"type": "string", "description": "WAV 文件绝对路径"},
					"language":    map[string]string{"type": "string", "description": "语言，目前只支持 zh"},
					"format":      map[string]string{"type": "string", "description": "音频格式，目前只支持 wav"},
					"sample_rate": map[string]interface{}{"type": "integer", "description": "采样率，从 WAV 头读取"},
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

// modelDir 返回模型目录：设置优先，其次 exe 同级的 model。
func modelDir() (string, error) {
	if p := strings.TrimSpace(pluginSetting("model_dir")); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), "model"), nil
}

// pluginSetting 读取宿主注入的配置（只含清单声明过的键）。
func pluginSetting(key string) string {
	p := strings.TrimSpace(os.Getenv("WIN7H_PLUGIN_CONFIG"))
	if p == "" {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var m map[string]string
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	return m[key]
}

func transcribe(a map[string]interface{}) (string, error) {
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
	if !st.Mode().IsRegular() || st.Size() > maxAudioBytes {
		return "", fmt.Errorf("音频文件不合法：%s", abs)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("读取音频失败：%v", err)
	}
	rate, pcm, err := parseWAV(data)
	if err != nil {
		return "", err
	}
	dir, err := modelDir()
	if err != nil {
		return "", err
	}
	rec, err := newVoskRecognizer(dir, rate)
	if err != nil {
		return "", err
	}
	defer rec.Close()

	var parts []string
	for len(pcm) > 0 {
		n := 4096
		if n > len(pcm) {
			n = len(pcm)
		}
		if text := rec.Accept(pcm[:n]); strings.TrimSpace(text) != "" {
			parts = append(parts, strings.TrimSpace(text))
		}
		pcm = pcm[n:]
	}
	if text := rec.Final(); strings.TrimSpace(text) != "" {
		parts = append(parts, strings.TrimSpace(text))
	}
	return strings.Join(parts, " "), nil
}

// parseWAV 读取 16 kHz 友好格式的 WAV：只接受 PCM 16 位单声道。
func parseWAV(data []byte) (int, []byte, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0, nil, errors.New("只支持 WAV 音频")
	}
	rate, channels, bits := 0, 0, 0
	pcm := []byte(nil)
	off := 12
	for off+8 <= len(data) {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		body := off + 8
		if size < 0 || body+size > len(data) {
			// 有的编码器把 data 长度写成 0 或是流式长度，按剩余字节处理。
			if id == "data" && body <= len(data) {
				size = len(data) - body
			} else {
				break
			}
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return 0, nil, errors.New("WAV fmt 段损坏")
			}
			channels = int(binary.LittleEndian.Uint16(data[body+2 : body+4]))
			rate = int(binary.LittleEndian.Uint32(data[body+4 : body+8]))
			bits = int(binary.LittleEndian.Uint16(data[body+14 : body+16]))
		case "data":
			pcm = data[body : body+size]
		}
		off = body + size
		if (size & 1) == 1 {
			off++
		}
	}
	if rate <= 0 || len(pcm) == 0 {
		return 0, nil, errors.New("WAV 缺少格式或音频数据")
	}
	if channels != 1 || bits != 16 {
		return 0, nil, fmt.Errorf("只支持 16 位单声道 WAV（当前 %d 声道 %d 位）", channels, bits)
	}
	return rate, pcm, nil
}

// extractVoskText 从 Vosk 返回的 JSON 里取 text 字段。
func extractVoskText(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return ""
	}
	return strings.TrimSpace(out.Text)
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
