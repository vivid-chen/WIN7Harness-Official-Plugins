package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"win7harness/pkg/plugin"
)

func TestRegistryAdminAddYankAndSign(t *testing.T) {
	dir := t.TempDir()
	indexPath := filepath.Join(dir, "index.json")
	keyPath := filepath.Join(dir, "index.key")
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join("..", "..", "registry", "plugins", "example-echo-1.0.0.zip")
	download := "https://example.com/example-echo-1.0.0.zip"

	if err := addPlugin(indexPath, zipPath, download, "", keyPath, "test", false); err != nil {
		t.Fatalf("add: %v", err)
	}
	verify := func() *plugin.Index {
		raw, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatal(err)
		}
		sigRaw, err := os.ReadFile(filepath.Join(dir, plugin.IndexSignatureFile))
		if err != nil {
			t.Fatal(err)
		}
		sig, err := plugin.ParseIndexSignature(sigRaw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := plugin.VerifyIndexSignature(raw, sig, map[string]string{"test": base64.StdEncoding.EncodeToString(pub)}); err != nil {
			t.Fatalf("verify: %v", err)
		}
		idx, _, err := plugin.ParseIndex(raw)
		if err != nil {
			t.Fatal(err)
		}
		return idx
	}
	idx := verify()
	if len(idx.Plugins) != 1 || idx.Plugins[0].ID != "example-echo" {
		t.Fatalf("index=%+v", idx)
	}
	if got := idx.Plugins[0].Versions[0]; got.Version != "1.0.0" || got.Download != download || got.AuthorPubkey == "" {
		t.Fatalf("version=%+v", got)
	}

	if err := addPlugin(indexPath, zipPath, download, "", keyPath, "test", false); err == nil {
		t.Fatal("duplicate version should fail without -force")
	}
	if err := addPlugin(indexPath, zipPath, download, "", keyPath, "test", true); err != nil {
		t.Fatalf("force add: %v", err)
	}
	if err := yankPlugin(indexPath, "example-echo", "1.0.0", keyPath, "test"); err != nil {
		t.Fatalf("yank: %v", err)
	}
	idx = verify()
	if !idx.Plugins[0].Versions[0].Yanked {
		t.Fatalf("not yanked: %+v", idx.Plugins[0].Versions[0])
	}
}
