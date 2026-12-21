//go:build windows

package main

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	dVosk           = syscall.NewLazyDLL("libvosk.dll")
	pSetLogLevel    = dVosk.NewProc("vosk_set_log_level")
	pModelNew       = dVosk.NewProc("vosk_model_new")
	pModelFree      = dVosk.NewProc("vosk_model_free")
	pRecognizerNew  = dVosk.NewProc("vosk_recognizer_new")
	pRecognizerFree = dVosk.NewProc("vosk_recognizer_free")
	pAccept         = dVosk.NewProc("vosk_recognizer_accept_waveform")
	pResult         = dVosk.NewProc("vosk_recognizer_result")
	pFinal          = dVosk.NewProc("vosk_recognizer_final_result")
)

type voskRecognizer struct {
	model uintptr
	rec   uintptr
}

// newVoskRecognizer 打开模型并创建识别器。
//
// 只在 386 构建上可用：vosk_recognizer_new 的第二个参数是 float，amd64 的
// Windows 调用约定要求它走 XMM 寄存器，而 Go 的 syscall 只能传整数。386 下
// 参数全部走栈，float 的位模式正好就是栈上的 4 字节。
func newVoskRecognizer(dir string, sampleRate int) (*voskRecognizer, error) {
	if runtime.GOARCH != "386" {
		return nil, fmt.Errorf("本地语音插件需要 32 位构建（在 x64 系统上通过 WOW64 运行）")
	}
	if sampleRate <= 0 {
		return nil, fmt.Errorf("采样率不合法：%d", sampleRate)
	}
	pSetLogLevel.Call(0)
	mp, err := syscall.BytePtrFromString(dir)
	if err != nil {
		return nil, err
	}
	model, _, _ := pModelNew.Call(uintptr(unsafe.Pointer(mp)))
	if model == 0 {
		return nil, fmt.Errorf("加载 Vosk 模型失败：%s", dir)
	}
	rate := math.Float32bits(float32(sampleRate))
	rec, _, _ := pRecognizerNew.Call(model, uintptr(rate))
	if rec == 0 {
		pModelFree.Call(model)
		return nil, fmt.Errorf("创建 Vosk 识别器失败")
	}
	return &voskRecognizer{model: model, rec: rec}, nil
}

// Accept 送入一段 PCM，返回已确定的文本（没有则为空）。
func (v *voskRecognizer) Accept(pcm []byte) string {
	if len(pcm) == 0 {
		return ""
	}
	r, _, _ := pAccept.Call(v.rec, uintptr(unsafe.Pointer(&pcm[0])), uintptr(len(pcm)))
	if r == 0 {
		return ""
	}
	return v.readResult(false)
}

// Final 结束识别并返回剩余文本。
func (v *voskRecognizer) Final() string { return v.readResult(true) }

func (v *voskRecognizer) readResult(final bool) string {
	var p uintptr
	if final {
		p, _, _ = pFinal.Call(v.rec)
	} else {
		p, _, _ = pResult.Call(v.rec)
	}
	return extractVoskText(cString((*byte)(unsafe.Pointer(p))))
}

func (v *voskRecognizer) Close() {
	if v.rec != 0 {
		pRecognizerFree.Call(v.rec)
		v.rec = 0
	}
	if v.model != 0 {
		pModelFree.Call(v.model)
		v.model = 0
	}
}

func cString(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}
