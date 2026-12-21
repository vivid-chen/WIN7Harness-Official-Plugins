package main

import "testing"

func TestNormalizeEOL(t *testing.T) {
	in := []byte("a\r\nb\rc\nd")
	if got := string(normalizeEOL(in, "lf")); got != "a\nb\nc\nd" {
		t.Fatalf("lf: %q", got)
	}
	if got := string(normalizeEOL(in, "crlf")); got != "a\r\nb\r\nc\r\nd" {
		t.Fatalf("crlf: %q", got)
	}
	if got := string(normalizeEOL(in, "keep")); got != string(in) {
		t.Fatalf("keep: %q", got)
	}
}

func TestDetectEncoding(t *testing.T) {
	if got := detectEncoding([]byte("中文 text")); got != "utf-8" {
		t.Fatalf("utf8: %s", got)
	}
	gbk := []byte{0xD6, 0xD0, 0xCE, 0xC4} // 「中文」的 GBK 字节
	if got := detectEncoding(gbk); got != "gbk" {
		t.Fatalf("gbk: %s", got)
	}
}

func TestRoundTripGBK(t *testing.T) {
	src := []byte("第一行\n第二行")
	gbk, err := encodeFromUTF8(src, "gbk", false)
	if err != nil {
		t.Fatal(err)
	}
	back, from, err := decodeToUTF8(gbk, "auto")
	if err != nil || from != "gbk" {
		t.Fatalf("decode: %v from=%s", err, from)
	}
	if string(back) != string(src) {
		t.Fatalf("round trip: %q", back)
	}
}
