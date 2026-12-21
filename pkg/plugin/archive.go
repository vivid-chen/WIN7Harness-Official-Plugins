package plugin

import (
	"archive/zip"
	"fmt"
	"os"
	"strings"
)

// ArchiveInfo 是插件 ZIP 只读校验的结果。
type ArchiveInfo struct {
	Manifest          *Manifest `json:"manifest"`
	Verified          bool      `json:"verified"`
	PubkeyFingerprint string    `json:"pubkey_fingerprint,omitempty"`
	Pubkey            string    `json:"pubkey,omitempty"`
	SHA256            string    `json:"sha256"`
	Size              int64     `json:"size"`
	Files             int       `json:"files"`
	UncompressedBytes int64     `json:"uncompressed_bytes"`
}

// ValidateArchive 只读校验插件 ZIP：条目安全与限额、根清单、清单签名与整包哈希。
// 不写任何文件、不执行插件代码、不做运行时检测；供市场提交审核与本地预检复用。
func ValidateArchive(zipPath string) (*ArchiveInfo, error) {
	zipPath = strings.TrimSpace(zipPath)
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("读取插件包失败：%w", err)
	}
	files, total, err := validateZipEntries(zr)
	zr.Close()
	if err != nil {
		return nil, err
	}

	m, verified, fp, err := inspectPackage(zipPath)
	if err != nil {
		return nil, err
	}
	sum, err := ComputeFileSHA256(zipPath)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(zipPath)
	if err != nil {
		return nil, err
	}
	pubkey := ""
	if verified {
		// 签名文件里就是作者公钥（base64），索引条目需要原样保存。
		if zr, err := zip.OpenReader(zipPath); err == nil {
			sigData, rerr := readRootFile(zr, SignatureFile, MaxManifestBytes)
			zr.Close()
			if rerr == nil {
				if sig, perr := ParseSignature(sigData); perr == nil {
					pubkey = sig.Pubkey
				}
			}
		}
	}
	return &ArchiveInfo{
		Manifest:          m,
		Verified:          verified,
		PubkeyFingerprint: fp,
		Pubkey:            pubkey,
		SHA256:            sum,
		Size:              st.Size(),
		Files:             files,
		UncompressedBytes: total,
	}, nil
}
