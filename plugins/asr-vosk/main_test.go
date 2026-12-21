package main

import (
	"encoding/binary"
	"testing"
)

func testWAV(rate, channels, bits int, pcm []byte) []byte {
	buf := make([]byte, 44+len(pcm))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:], uint32(36+len(pcm)))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:], 16)
	binary.LittleEndian.PutUint16(buf[20:], 1)
	binary.LittleEndian.PutUint16(buf[22:], uint16(channels))
	binary.LittleEndian.PutUint32(buf[24:], uint32(rate))
	binary.LittleEndian.PutUint32(buf[28:], uint32(rate*channels*bits/8))
	binary.LittleEndian.PutUint16(buf[32:], uint16(channels*bits/8))
	binary.LittleEndian.PutUint16(buf[34:], uint16(bits))
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:], uint32(len(pcm)))
	copy(buf[44:], pcm)
	return buf
}

func TestParseWAV(t *testing.T) {
	pcm := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	rate, got, err := parseWAV(testWAV(16000, 1, 16, pcm))
	if err != nil || rate != 16000 || len(got) != len(pcm) {
		t.Fatalf("rate=%d len=%d err=%v", rate, len(got), err)
	}

	if _, _, err := parseWAV(testWAV(16000, 2, 16, pcm)); err == nil {
		t.Fatal("双声道应被拒绝")
	}
	if _, _, err := parseWAV(testWAV(16000, 1, 8, pcm)); err == nil {
		t.Fatal("8 位应被拒绝")
	}
	if _, _, err := parseWAV([]byte("not a wav")); err == nil {
		t.Fatal("非 WAV 应被拒绝")
	}
	if _, _, err := parseWAV(testWAV(16000, 1, 16, nil)); err == nil {
		t.Fatal("没有音频数据应被拒绝")
	}
}

func TestExtractVoskText(t *testing.T) {
	cases := map[string]string{
		`{"text":"你好 世界"}`:        "你好 世界",
		`{"text":"","partial":1}`: "",
		`not json`:                "",
		``:                        "",
	}
	for in, want := range cases {
		if got := extractVoskText(in); got != want {
			t.Errorf("extractVoskText(%q)=%q want %q", in, got, want)
		}
	}
}
