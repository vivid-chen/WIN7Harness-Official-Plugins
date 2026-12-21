// Command image-tools 是一个 MCP stdio 插件：图片信息、格式转换、缩放、压缩与批量处理。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
)

const (
	pluginName    = "image-tools"
	maxImageBytes = 64 << 20 // 64MB
	maxPixels     = 80 << 20 // 8000 万像素，防压缩炸弹
)

func init() {
	// x/image/bmp 不会自动注册；重复注册无害。
	image.RegisterFormat("bmp", "BM", bmp.Decode, bmp.DecodeConfig)
}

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
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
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
	str := map[string]string{"type": "string"}
	num := map[string]string{"type": "integer"}
	boolT := map[string]string{"type": "boolean"}
	return []map[string]interface{}{
		{
			"name":        "image_info",
			"description": "读取图片信息（格式、尺寸、大小）；传目录则列出其中所有图片。",
			"inputSchema": map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{"path": str},
				"required":   []string{"path"},
			},
		},
		{
			"name":        "image_convert",
			"description": "转换图片格式（png / jpg / gif / bmp，由输出扩展名决定）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":  str,
					"output": str,
					"quality": map[string]string{"type": "integer", "description": "JPEG 质量 1-100，默认 85"},
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "image_resize",
			"description": "缩放图片：按宽度、高度、百分比，默认保持宽高比。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":       str,
					"output":      str,
					"width":       num,
					"height":      num,
					"percent":     num,
					"keep_aspect": boolT,
					"quality":     num,
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "image_compress",
			"description": "压缩图片（JPEG 重编码 / PNG 最优压缩）。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"input":   str,
					"output":  str,
					"quality": map[string]string{"type": "integer", "description": "JPEG 质量 1-100，默认 78"},
				},
				"required": []string{"input", "output"},
			},
		},
		{
			"name":        "image_batch",
			"description": "批量处理目录内图片：resize / convert / compress，输出到另一个目录。",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"dir":        str,
					"output_dir": str,
					"op":         map[string]string{"type": "string", "description": "resize | convert | compress"},
					"width":      num,
					"height":     num,
					"percent":    num,
					"format":     map[string]string{"type": "string", "description": "convert 时的目标格式：png / jpg / gif / bmp"},
					"quality":    num,
				},
				"required": []string{"dir", "output_dir", "op"},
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
	case "image_info":
		out, err = imageInfo(params.Arguments)
	case "image_convert":
		out, err = imageConvert(params.Arguments)
	case "image_resize":
		out, err = imageResize(params.Arguments)
	case "image_compress":
		out, err = imageCompress(params.Arguments)
	case "image_batch":
		out, err = imageBatch(params.Arguments)
	default:
		return rpcFail(req, -32601, "unknown tool: "+params.Name)
	}
	if err != nil {
		return toolError(req, err.Error())
	}
	return toolOK(req, out)
}

// ── 工具实现 ──

func imageInfo(a map[string]interface{}) (string, error) {
	p, err := absFile(argString(a, "path"), true)
	if err != nil {
		return "", err
	}
	st, _ := os.Stat(p)
	if st.IsDir() {
		names := imageFilesInDir(p)
		if len(names) == 0 {
			return "目录里没有可识别的图片：" + p, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "目录：%s（%d 张图片）\n", p, len(names))
		for _, n := range names {
			full := filepath.Join(p, n)
			if cfg, format, err := decodeConfig(full); err == nil {
				fmt.Fprintf(&b, "- %s：%s %dx%d\n", n, format, cfg.Width, cfg.Height)
			} else {
				fmt.Fprintf(&b, "- %s：读取失败（%v）\n", n, err)
			}
		}
		return strings.TrimRight(b.String(), "\n"), nil
	}
	cfg, format, err := decodeConfig(p)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("文件：%s\n格式：%s\n尺寸：%dx%d\n大小：%s", p, format, cfg.Width, cfg.Height, humanSize(st.Size())), nil
}

func imageConvert(a map[string]interface{}) (string, error) {
	in, out, err := inOutImage(a)
	if err != nil {
		return "", err
	}
	img, _, err := loadImage(in)
	if err != nil {
		return "", err
	}
	if err := saveImage(out, img, argInt(a, "quality", 85)); err != nil {
		return "", err
	}
	st, _ := os.Stat(out)
	return fmt.Sprintf("已转换 → %s（%s）", out, humanSize(st.Size())), nil
}

func imageResize(a map[string]interface{}) (string, error) {
	in, out, err := inOutImage(a)
	if err != nil {
		return "", err
	}
	img, _, err := loadImage(in)
	if err != nil {
		return "", err
	}
	bound := img.Bounds()
	tw, th := targetSize(bound.Dx(), bound.Dy(), argInt(a, "width", 0), argInt(a, "height", 0), argInt(a, "percent", 0), argBoolDef(a, "keep_aspect", true))
	if tw == bound.Dx() && th == bound.Dy() {
		return "", errors.New("目标尺寸与原图相同，请指定 width / height / percent")
	}
	if int64(tw)*int64(th) > maxPixels {
		return "", fmt.Errorf("目标尺寸过大：%dx%d", tw, th)
	}
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, bound, draw.Over, nil)
	if err := saveImage(out, dst, argInt(a, "quality", 85)); err != nil {
		return "", err
	}
	return fmt.Sprintf("已缩放 %dx%d → %dx%d → %s", bound.Dx(), bound.Dy(), tw, th, out), nil
}

func imageCompress(a map[string]interface{}) (string, error) {
	in, out, err := inOutImage(a)
	if err != nil {
		return "", err
	}
	img, _, err := loadImage(in)
	if err != nil {
		return "", err
	}
	if err := saveImage(out, img, argInt(a, "quality", 78)); err != nil {
		return "", err
	}
	before, _ := os.Stat(in)
	after, _ := os.Stat(out)
	return fmt.Sprintf("已压缩 → %s（%s → %s）", out, humanSize(before.Size()), humanSize(after.Size())), nil
}

func imageBatch(a map[string]interface{}) (string, error) {
	dir, err := absFile(argString(a, "dir"), true)
	if err != nil {
		return "", err
	}
	if st, _ := os.Stat(dir); !st.IsDir() {
		return "", errors.New("dir 必须是目录")
	}
	outDir := strings.TrimSpace(argString(a, "output_dir"))
	if outDir == "" {
		return "", errors.New("output_dir 不能为空")
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return "", err
	}
	op := strings.ToLower(argString(a, "op"))
	if op != "resize" && op != "convert" && op != "compress" {
		return "", errors.New("op 必须是 resize / convert / compress")
	}
	format := strings.ToLower(strings.TrimPrefix(argString(a, "format"), "."))
	names := imageFilesInDir(dir)
	if len(names) == 0 {
		return "目录里没有可识别的图片：" + dir, nil
	}
	var okN, failN int
	var failures []string
	for _, n := range names {
		src := filepath.Join(dir, n)
		ext := filepath.Ext(n)
		dstExt := ext
		if op == "convert" && format != "" {
			dstExt = "." + format
		}
		dst := filepath.Join(absOut, strings.TrimSuffix(n, ext)+dstExt)
		if err := processOne(src, dst, op, a); err != nil {
			failN++
			if len(failures) < 5 {
				failures = append(failures, n+"："+err.Error())
			}
			continue
		}
		okN++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "批量 %s：成功 %d，失败 %d → %s", op, okN, failN, absOut)
	if len(failures) > 0 {
		b.WriteString("\n失败示例：\n- " + strings.Join(failures, "\n- "))
	}
	return b.String(), nil
}

func processOne(src, dst, op string, a map[string]interface{}) error {
	img, _, err := loadImage(src)
	if err != nil {
		return err
	}
	quality := argInt(a, "quality", 85)
	if op == "resize" {
		bound := img.Bounds()
		tw, th := targetSize(bound.Dx(), bound.Dy(), argInt(a, "width", 0), argInt(a, "height", 0), argInt(a, "percent", 0), argBoolDef(a, "keep_aspect", true))
		if int64(tw)*int64(th) > maxPixels {
			return fmt.Errorf("目标尺寸过大：%dx%d", tw, th)
		}
		dstImg := image.NewRGBA(image.Rect(0, 0, tw, th))
		draw.CatmullRom.Scale(dstImg, dstImg.Bounds(), img, bound, draw.Over, nil)
		img = dstImg
	} else if op == "compress" {
		quality = argInt(a, "quality", 78)
	}
	return saveImage(dst, img, quality)
}

// ── 图片 IO ──

func decodeConfig(path string) (image.Config, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return image.Config{}, "", err
	}
	defer f.Close()
	return image.DecodeConfig(f)
}

func loadImage(path string) (image.Image, string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, "", fmt.Errorf("文件不存在：%s", path)
	}
	if !st.Mode().IsRegular() {
		return nil, "", fmt.Errorf("不是普通文件：%s", path)
	}
	if st.Size() > maxImageBytes {
		return nil, "", fmt.Errorf("图片超过 %d MB：%s", maxImageBytes>>20, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return nil, "", fmt.Errorf("不是可识别的图片：%s", path)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, "", fmt.Errorf("图片尺寸过大（%dx%d），已拒绝", cfg.Width, cfg.Height)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, "", err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, "", fmt.Errorf("解码失败：%v", err)
	}
	return img, format, nil
}

func saveImage(path string, img image.Image, quality int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".jpg", ".jpeg":
		if quality < 1 || quality > 100 {
			quality = 85
		}
		// JPEG 不支持透明通道：先铺白底。
		rgba := image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(rgba, img.Bounds(), img, img.Bounds().Min, draw.Over)
		if err := jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: quality}); err != nil {
			return err
		}
	case ".png":
		if err := png.Encode(&buf, img); err != nil {
			return err
		}
	case ".gif":
		if err := gif.Encode(&buf, img, nil); err != nil {
			return err
		}
	case ".bmp":
		if err := bmp.Encode(&buf, img); err != nil {
			return err
		}
	default:
		return fmt.Errorf("不支持的输出格式：%s（用 .jpg/.png/.gif/.bmp）", ext)
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func imageFilesInDir(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".jpg", ".jpeg", ".png", ".gif", ".bmp":
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

func intMax(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func targetSize(srcW, srcH, width, height, percent int, keepAspect bool) (int, int) {
	srcW, srcH = intMax(1, srcW), intMax(1, srcH)
	if percent > 0 {
		return intMax(1, srcW*percent/100), intMax(1, srcH*percent/100)
	}
	if width <= 0 && height <= 0 {
		return srcW, srcH
	}
	if keepAspect {
		if width > 0 && height > 0 {
			r := math.Min(float64(width)/float64(srcW), float64(height)/float64(srcH))
			return intMax(1, int(float64(srcW)*r)), intMax(1, int(float64(srcH)*r))
		}
		if width > 0 {
			return width, intMax(1, srcH*width/srcW)
		}
		return intMax(1, srcW*height/srcH), height
	}
	if width <= 0 {
		width = srcW
	}
	if height <= 0 {
		height = srcH
	}
	return width, height
}

// ── 路径与参数 ──

func inOutImage(a map[string]interface{}) (string, string, error) {
	in, err := absFile(argString(a, "input"), true)
	if err != nil {
		return "", "", err
	}
	out, err := absFile(argString(a, "output"), false)
	if err != nil {
		return "", "", err
	}
	if strings.EqualFold(in, out) {
		return "", "", errors.New("输出文件不能覆盖输入文件")
	}
	return in, out, nil
}

func absFile(raw string, mustExist bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("路径不能为空")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if mustExist {
		if _, err := os.Stat(abs); err != nil {
			return "", fmt.Errorf("路径不存在：%s", abs)
		}
	}
	return abs, nil
}

func argString(a map[string]interface{}, key string) string {
	v, _ := a[key].(string)
	return strings.TrimSpace(v)
}

func argBoolDef(a map[string]interface{}, key string, def bool) bool {
	v, ok := a[key].(bool)
	if !ok {
		return def
	}
	return v
}

func argInt(a map[string]interface{}, key string, def int) int {
	switch v := a[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return def
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// ── JSON-RPC ──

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
