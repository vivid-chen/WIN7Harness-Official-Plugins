package plugin

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// SignatureSchemaVersion 是 plugin.sig.json 的结构版本。
const SignatureSchemaVersion = 1

// Signature 是作者对 harness-plugin.json 原始字节的 Ed25519 签名。
type Signature struct {
	SchemaVersion  int    `json:"schema_version"`
	Algo           string `json:"algo"`
	ManifestSHA256 string `json:"manifest_sha256"`
	Pubkey         string `json:"pubkey"`
	Signature      string `json:"signature"`
}

// ParseSignature 严格解析签名文件。
func ParseSignature(data []byte) (*Signature, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("签名文件为空")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var sig Signature
	if err := dec.Decode(&sig); err != nil {
		return nil, fmt.Errorf("签名文件解析失败：%w", err)
	}
	var extra interface{}
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("签名文件存在多余内容")
	}
	if sig.SchemaVersion != SignatureSchemaVersion {
		return nil, fmt.Errorf("签名 schema_version=%d 不受支持", sig.SchemaVersion)
	}
	if strings.ToLower(strings.TrimSpace(sig.Algo)) != "ed25519" {
		return nil, fmt.Errorf("不支持的签名算法：%s", sig.Algo)
	}
	return &sig, nil
}

// VerifyManifestSignature 校验清单哈希与 Ed25519 签名。
// expectedPubkey 非空时（base64 原始 32 字节）要求签名公钥与之一致。
// 返回公钥字节与稳定指纹。
func VerifyManifestSignature(manifest []byte, sig *Signature, expectedPubkey string) ([]byte, string, error) {
	if sig == nil {
		return nil, "", fmt.Errorf("签名文件为空")
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig.Pubkey))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, "", fmt.Errorf("签名公钥格式非法")
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig.Signature))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return nil, "", fmt.Errorf("签名值格式非法")
	}
	sum := sha256.Sum256(manifest)
	actual := hex.EncodeToString(sum[:])
	if !strings.EqualFold(actual, strings.TrimSpace(sig.ManifestSHA256)) {
		return nil, "", fmt.Errorf("清单哈希不匹配")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), manifest, sigBytes) {
		return nil, "", fmt.Errorf("签名不匹配")
	}
	if exp := strings.TrimSpace(expectedPubkey); exp != "" {
		want, derr := base64.StdEncoding.DecodeString(exp)
		if derr != nil || len(want) != ed25519.PublicKeySize {
			return nil, "", fmt.Errorf("期望公钥格式非法")
		}
		if !bytes.Equal(want, pub) {
			return nil, "", fmt.Errorf("作者公钥与索引不一致")
		}
	}
	return pub, PublicKeyFingerprint(pub), nil
}

// PublicKeyFingerprint 返回 sha256(pubkey) 前 8 字节的十六进制。
func PublicKeyFingerprint(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// ComputeFileSHA256 计算文件哈希，返回小写十六进制。
func ComputeFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifyPackageHash 校验包文件 SHA256 与期望值（大小写不敏感）。
func VerifyPackageHash(path, expected string) error {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return nil
	}
	actual, err := ComputeFileSHA256(path)
	if err != nil {
		return fmt.Errorf("读取插件包失败：%w", err)
	}
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("哈希不匹配：期望 %s，实际 %s", expected, actual)
	}
	return nil
}
