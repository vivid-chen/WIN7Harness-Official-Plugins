//go:build !windows

package main

import "fmt"

type voskRecognizer struct{}

func newVoskRecognizer(dir string, sampleRate int) (*voskRecognizer, error) {
	return nil, fmt.Errorf("本地语音识别只支持 Windows")
}

func (v *voskRecognizer) Accept(pcm []byte) string { return "" }

func (v *voskRecognizer) Final() string { return "" }

func (v *voskRecognizer) Close() {}
