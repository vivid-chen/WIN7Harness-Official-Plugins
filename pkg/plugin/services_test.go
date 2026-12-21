package plugin

import "testing"

func TestServiceRegistry(t *testing.T) {
	s, ok := LookupService(AudioTranscribe.Name)
	if !ok {
		t.Fatalf("缺少服务 %s", AudioTranscribe.Name)
	}
	if s.Tool != "asr.transcribe" {
		t.Fatalf("工具名=%q", s.Tool)
	}
	if !s.Sensitive || s.Timeout <= 0 {
		t.Fatalf("敏感级别或超时未设置：%+v", s)
	}
	if _, ok := LookupService("audio.nope"); ok {
		t.Fatal("未知服务不应存在")
	}
	if len(ServiceNames()) == 0 {
		t.Fatal("服务列表为空")
	}
}
