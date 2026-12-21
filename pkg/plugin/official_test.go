package plugin

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

func TestOfficialIndexDefaults(t *testing.T) {
	u, err := url.Parse(DefaultIndexURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		t.Fatalf("DefaultIndexURL=%q", DefaultIndexURL)
	}
	raw, err := base64.StdEncoding.DecodeString(OfficialIndexPubkey)
	if err != nil || len(raw) != 32 {
		t.Fatalf("OfficialIndexPubkey 不是 32 字节 Ed25519 公钥：%v", err)
	}
	keys := TrustedIndexKeys(nil)
	if keys[OfficialIndexKeyID] != OfficialIndexPubkey {
		t.Fatalf("官方公钥没有进入 TrustedIndexKeys：%+v", keys)
	}
}

// TestOfficialTrustFilesMatch 保证内置官方信任根与默认索引指向独立官方插件仓库。
// 官方索引、信任根与示例包已迁往 zarakane1337-arch/WIN7Harness-Official-Plugins，
// 本仓库不再持有 registry/ 下的文件，只校验客户端内置值本身。
func TestOfficialTrustFilesMatch(t *testing.T) {
	// a) 内置公钥必须是合法的 32 字节 Ed25519 公钥（base64 原始字节）。
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(OfficialIndexPubkey))
	if err != nil {
		t.Fatalf("OfficialIndexPubkey 不是合法 base64：%v", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		t.Fatalf("OfficialIndexPubkey 解码后长度=%d，期望 %d 字节 Ed25519 公钥", len(raw), ed25519.PublicKeySize)
	}
	if ed25519.PublicKey(raw).Equal(ed25519.PublicKey(make([]byte, ed25519.PublicKeySize))) {
		t.Fatal("OfficialIndexPubkey 不能全零")
	}

	// b) 默认索引地址必须指向官方插件仓库。
	u, err := url.Parse(DefaultIndexURL)
	if err != nil {
		t.Fatalf("DefaultIndexURL 解析失败：%v", err)
	}
	if u.Scheme != "https" || !strings.EqualFold(u.Host, "raw.githubusercontent.com") {
		t.Fatalf("DefaultIndexURL=%q，应指向 raw.githubusercontent.com", DefaultIndexURL)
	}
	if !strings.HasPrefix(u.Path, "/zarakane1337-arch/WIN7Harness-Official-Plugins/") {
		t.Fatalf("DefaultIndexURL=%q，未指向官方插件仓库 zarakane1337-arch/WIN7Harness-Official-Plugins", DefaultIndexURL)
	}
}
