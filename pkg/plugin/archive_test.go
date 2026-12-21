package plugin

import (
	"strings"
	"testing"
)

func TestValidateArchiveUnsigned(t *testing.T) {
	info, err := ValidateArchive(validZip(t))
	if err != nil {
		t.Fatalf("ValidateArchive: %v", err)
	}
	if info.Manifest.ID != "demo-plugin" || info.Manifest.Version != "1.2.3" {
		t.Fatalf("unexpected manifest: %+v", info.Manifest)
	}
	if info.Verified || info.PubkeyFingerprint != "" {
		t.Fatalf("无签名包不应标记已验证：%+v", info)
	}
	if len(info.SHA256) != 64 || info.Size == 0 || info.Files != 3 {
		t.Fatalf("unexpected archive info: %+v", info)
	}
}

func TestValidateArchiveSigned(t *testing.T) {
	pub, priv := testKey(t)
	manifest := validManifestJSON()
	info, err := ValidateArchive(signedZip(t, manifest, priv))
	if err != nil {
		t.Fatalf("ValidateArchive: %v", err)
	}
	if !info.Verified {
		t.Fatal("签名包应标记已验证")
	}
	if info.PubkeyFingerprint != PublicKeyFingerprint(pub) {
		t.Fatalf("fingerprint = %q", info.PubkeyFingerprint)
	}
}

func TestValidateArchiveRejectsTraversalWithoutWriting(t *testing.T) {
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: validManifestJSON()},
		{name: "../evil.txt", body: "x"},
	})
	_, err := ValidateArchive(p)
	if err == nil {
		t.Fatal("路径穿越应被拒绝")
	}
	if !strings.Contains(err.Error(), "路径穿越") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateArchiveRejectsTamperedSignature(t *testing.T) {
	_, priv := testKey(t)
	manifest := validManifestJSON()
	p := writeTestZip(t, []zipEntry{
		{name: ManifestFile, body: manifest},
		{name: SignatureFile, body: signatureJSON(t, []byte(manifest+" "), priv)},
	})
	if _, err := ValidateArchive(p); err == nil {
		t.Fatal("签名不匹配应被拒绝")
	}
}
