package main

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testWAV() []byte {
	const rate = 16000
	data := make([]byte, 320) // 160 个采样点的静音
	buf := make([]byte, 44+len(data))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:], uint32(36+len(data)))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:], 16)
	binary.LittleEndian.PutUint16(buf[20:], 1)
	binary.LittleEndian.PutUint16(buf[22:], 1)
	binary.LittleEndian.PutUint32(buf[24:], rate)
	binary.LittleEndian.PutUint32(buf[28:], rate*2)
	binary.LittleEndian.PutUint16(buf[32:], 2)
	binary.LittleEndian.PutUint16(buf[34:], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:], uint32(len(data)))
	return buf
}

func writeTestAudio(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTranscribeSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			t.Errorf("path=%q", r.URL.Path)
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Errorf("缺少 Authorization")
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			t.Errorf("multipart: %v", err)
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("file: %v", err)
			return
		}
		f.Close()
		if r.FormValue("language") != "zh" {
			t.Errorf("language=%q", r.FormValue("language"))
		}
		if r.FormValue("model") != "test-model" {
			t.Errorf("model=%q", r.FormValue("model"))
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "你好世界"})
	}))
	defer srv.Close()

	t.Setenv("WIN7H_PLUGIN_CONFIG", "")
	t.Setenv("ASR_BASE_URL", srv.URL+"/v1")
	t.Setenv("ASR_API_KEY", "sk-test")
	t.Setenv("ASR_MODEL", "test-model")

	out, err := transcribe(map[string]interface{}{"audio_path": writeTestAudio(t, testWAV()), "language": "zh"})
	if err != nil || out != "你好世界" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestTranscribeRejects(t *testing.T) {
	t.Setenv("WIN7H_PLUGIN_CONFIG", "")
	t.Setenv("ASR_API_KEY", "")
	if _, err := transcribe(map[string]interface{}{"audio_path": writeTestAudio(t, testWAV())}); err == nil || !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("缺少 Key 应报错：%v", err)
	}

	t.Setenv("ASR_API_KEY", "sk-test")
	if _, err := transcribe(map[string]interface{}{"audio_path": writeTestAudio(t, []byte("not wav"))}); err == nil {
		t.Fatal("非 WAV 应被拒绝")
	}
	if _, err := transcribe(map[string]interface{}{"audio_path": filepath.Join(t.TempDir(), "missing.wav")}); err == nil {
		t.Fatal("不存在的文件应被拒绝")
	}
}

func TestLoadSettingsFromConfigFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"base_url":"https://x/v1","api_key":"k","model":"m"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WIN7H_PLUGIN_CONFIG", p)
	t.Setenv("ASR_BASE_URL", "")
	t.Setenv("ASR_API_KEY", "")
	t.Setenv("ASR_MODEL", "")
	s := loadSettings()
	if s.BaseURL != "https://x/v1" || s.APIKey != "k" || s.Model != "m" {
		t.Fatalf("settings=%+v", s)
	}
}
