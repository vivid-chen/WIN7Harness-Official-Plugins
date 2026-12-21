package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"win7harness/pkg/plugin"
)

func main() {
	gen := flag.Bool("gen", false, "生成 Ed25519 密钥对")
	prefix := flag.String("prefix", "plugin-key", "-gen 的输出前缀")
	keyPath := flag.String("key", "", "私钥文件（base64 64 字节）")
	inPath := flag.String("in", "", "待签名 JSON")
	outPath := flag.String("out", "", "输出签名文件；空则打印到 stdout")
	kind := flag.String("kind", "plugin", "plugin | index")
	keyID := flag.String("key-id", "", "index 签名的 key_id")
	flag.Parse()

	if *gen {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fail(err)
		}
		privB64 := base64.StdEncoding.EncodeToString(priv)
		pubB64 := base64.StdEncoding.EncodeToString(pub)
		if err := os.WriteFile(*prefix+".key", []byte(privB64+"\n"), 0o600); err != nil {
			fail(err)
		}
		if err := os.WriteFile(*prefix+".pub", []byte(pubB64+"\n"), 0o644); err != nil {
			fail(err)
		}
		fmt.Printf("private=%s.key（不要提交）\npublic=%s.pub\nfingerprint=%s\n",
			*prefix, *prefix, plugin.PublicKeyFingerprint(pub))
		return
	}

	if *keyPath == "" || *inPath == "" {
		fail(fmt.Errorf("签名需要 -key 与 -in；生成密钥用 -gen"))
	}
	priv, err := readPrivateKey(*keyPath)
	if err != nil {
		fail(err)
	}
	raw, err := os.ReadFile(*inPath)
	if err != nil {
		fail(fmt.Errorf("读取输入失败：%w", err))
	}
	sum := sha256.Sum256(raw)
	sig := ed25519.Sign(priv, raw)
	pubB64 := base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))

	var obj interface{}
	switch *kind {
	case "plugin":
		obj = map[string]interface{}{
			"schema_version":  1,
			"algo":            "ed25519",
			"manifest_sha256": hex.EncodeToString(sum[:]),
			"pubkey":          pubB64,
			"signature":       base64.StdEncoding.EncodeToString(sig),
		}
	case "index":
		if *keyID == "" {
			fail(fmt.Errorf("index 签名需要 -key-id"))
		}
		obj = map[string]interface{}{
			"schema_version": 1,
			"key_id":         *keyID,
			"index_sha256":   hex.EncodeToString(sum[:]),
			"signature":      base64.StdEncoding.EncodeToString(sig),
		}
	default:
		fail(fmt.Errorf("未知 -kind：%s（plugin|index）", *kind))
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		fail(err)
	}
	if *outPath == "" {
		fmt.Println(string(data))
		return
	}
	if err := os.WriteFile(*outPath, data, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("signed=%s\nfingerprint=%s\n", *outPath, plugin.PublicKeyFingerprint(priv.Public().(ed25519.PublicKey)))
}

func readPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取私钥失败：%w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(stringsTrim(string(data)))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("私钥必须是 base64 的 %d 字节 Ed25519 私钥", ed25519.PrivateKeySize)
	}
	return ed25519.PrivateKey(raw), nil
}

func stringsTrim(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "FAIL:", err)
	os.Exit(1)
}
