package core

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// SaveAttachmentFile 把用户拖入的非图片文件保存到会话附件目录。
// 文件名用内容哈希前缀 + 安全后的原文件名，避免同名覆盖和路径穿越；
// 返回的绝对路径只用于本轮消息和本地诊断，不参与远程请求体。
func SaveAttachmentFile(convID, originalName string, raw []byte) (string, error) {
	dir, err := EnsureAttachDir(convID)
	if err != nil {
		return "", err
	}
	sum := sha1.Sum(raw)
	prefix := hex.EncodeToString(sum[:8])
	name := sanitizeAttachmentName(originalName)
	if name == "" {
		name = "attachment"
	}
	p := filepath.Join(dir, prefix+"-"+name)
	if st, err := os.Stat(p); err == nil && st.Size() == int64(len(raw)) {
		return p, nil
	}
	if err := WriteFileAtomic(p, raw, 0o644); err != nil {
		return "", err
	}
	return p, nil
}

// AttachmentDisplayName 去掉保存时加的内容哈希前缀，恢复用户看到的文件名。
func AttachmentDisplayName(path string) string {
	base := filepath.Base(path)
	if i := strings.IndexByte(base, '-'); i == 16 {
		ok := true
		for _, c := range base[:i] {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				ok = false
				break
			}
		}
		if ok {
			return base[i+1:]
		}
	}
	return base
}

func sanitizeAttachmentName(name string) string {
	name = strings.ReplaceAll(strings.TrimSpace(name), `\`, `/`)
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 32:
			return -1
		case strings.ContainsRune(`<>:"/\|?*`, r):
			return '_'
		default:
			return r
		}
	}, name)
	name = strings.TrimRight(name, " .")
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}
