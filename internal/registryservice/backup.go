package registryservice

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Backup 把 bbolt 数据库和公开目录打包成一个 ZIP。
// 服务应先停止，避免数据库快照与磁盘文件不一致。
func Backup(dataDir, publicDir, outPath string) error {
	dbPath := filepath.Join(dataDir, "registry.db")
	db, err := bolt.Open(dbPath, 0o600, &bolt.Options{ReadOnly: true, Timeout: 3 * time.Second})
	if err != nil {
		return fmt.Errorf("打开数据库失败（服务是否仍在运行？）：%w", err)
	}
	tmp, err := os.CreateTemp("", "registry-backup-*.db")
	if err != nil {
		db.Close()
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	writeErr := db.View(func(tx *bolt.Tx) error {
		_, err := tx.WriteTo(tmp)
		return err
	})
	closeErr := tmp.Close()
	dbErr := db.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if dbErr != nil {
		return dbErr
	}

	out, err := os.Create(outPath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	add := func(name, src string) error {
		f, err := os.Open(src)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(st)
		if err != nil {
			return err
		}
		hdr.Name = name
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		return err
	}
	zipErr := add("registry.db", tmpPath)
	if zipErr == nil {
		zipErr = walkInto(zw, publicDir, "public/")
	}
	if zipErr == nil {
		zipErr = walkInto(zw, filepath.Join(dataDir, "quarantine"), "quarantine/")
	}
	closeZipErr := zw.Close()
	closeOutErr := out.Close()
	if zipErr != nil {
		return zipErr
	}
	if closeZipErr != nil {
		return closeZipErr
	}
	return closeOutErr
}

// Restore 解压 Backup 产物。目标目录必须为空或不存在，避免覆盖线上数据。
func Restore(zipPath, dataDir, publicDir string) error {
	if err := ensureEmptyOrMissing(dataDir); err != nil {
		return fmt.Errorf("data 目录不可用：%w", err)
	}
	if err := ensureEmptyOrMissing(publicDir); err != nil {
		return fmt.Errorf("public 目录不可用：%w", err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	tmp, err := os.MkdirTemp("", "registry-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		clean := filepath.ToSlash(filepath.Clean(name))
		if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") {
			return fmt.Errorf("备份包含非法路径：%q", f.Name)
		}
		if clean != "registry.db" && !strings.HasPrefix(clean, "public/") && !strings.HasPrefix(clean, "quarantine/") {
			return fmt.Errorf("备份包含未知条目：%q", f.Name)
		}
		dest := filepath.Join(tmp, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, 1<<30))
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(tmp, "registry.db"), filepath.Join(dataDir, "registry.db")); err != nil {
		return err
	}
	if q := filepath.Join(tmp, "quarantine"); pathExists(q) {
		if err := os.Rename(q, filepath.Join(dataDir, "quarantine")); err != nil {
			return err
		}
	}
	// public 目标已确认为空目录或不存在；空目录先删掉，rename 才能成功。
	if err := os.RemoveAll(publicDir); err != nil {
		return err
	}
	return os.Rename(filepath.Join(tmp, "public"), publicDir)
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// walkInto 把 src 下的普通文件按 prefix 加入 ZIP；src 不存在时跳过。
func walkInto(zw *zip.Writer, src, prefix string) error {
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return nil
	}
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = prefix + filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		return err
	})
}

func ensureEmptyOrMissing(dir string) error {
	ents, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(ents) != 0 {
		return fmt.Errorf("目录非空：%s", dir)
	}
	return nil
}
