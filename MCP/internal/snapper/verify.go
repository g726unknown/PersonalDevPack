package snapper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

type Verification struct {
	SnapshotID string
	Checked    int
	Errors     []string
}

// Verify 只依赖快照。用户迁移后，源目录和清单都可以不存在。
func (e *Engine) Verify(ctx context.Context) (Verification, error) {
	unlock, err := e.lock(false)
	if errors.Is(err, os.ErrNotExist) {
		return Verification{}, ErrNoSnapshot
	}
	if err != nil {
		return Verification{}, err
	}
	defer unlock()
	m, err := e.latestManifest()
	if err != nil {
		return Verification{}, err
	}
	return e.verify(ctx, m)
}

func (e *Engine) verify(ctx context.Context, m *Manifest) (Verification, error) {
	v := Verification{SnapshotID: m.SnapshotID, Errors: []string{}}
	root, err := os.OpenRoot(filepath.Join(e.root, m.SnapshotID))
	if err != nil {
		return v, err
	}
	defer root.Close()
	for _, d := range m.Directories {
		if err := ctx.Err(); err != nil {
			return v, err
		}
		v.Checked++
		if err := checkEntry(root, FileEntry{Path: d.Path, Mode: d.Mode}, true); err != nil {
			v.Errors = append(v.Errors, fmt.Sprintf("%s: %v", d.Path, err))
		}
	}
	for _, f := range m.Files {
		if err := ctx.Err(); err != nil {
			return v, err
		}
		v.Checked++
		if err := checkEntry(root, f, false); err != nil {
			v.Errors = append(v.Errors, fmt.Sprintf("%s: %v", f.Path, err))
		}
	}
	return v, nil
}

// os.Root 限制手改账本指向快照外；链接只比较原始字符串，不读目标。
func checkEntry(root *os.Root, f FileEntry, dir bool) error {
	if !filepath.IsAbs(f.Path) || filepath.Clean(f.Path) != f.Path || f.Path == "/" {
		return errors.New("invalid manifest path")
	}
	name := mirror(f.Path)
	fi, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%04o", fi.Mode().Perm()) != f.Mode {
		return errors.New("permission mismatch")
	}
	switch {
	case dir:
		if !fi.IsDir() {
			return errors.New("expected directory")
		}
	case f.Target != "":
		target, err := root.Readlink(name)
		if err != nil {
			return err
		}
		if target != f.Target {
			return errors.New("symlink target mismatch")
		}
	default:
		if !fi.Mode().IsRegular() {
			return errors.New("expected regular file")
		}
		if fi.Size() != f.Size {
			return errors.New("size mismatch")
		}
		in, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer in.Close()
		h := sha256.New()
		if _, err := io.Copy(h, in); err != nil {
			return err
		}
		if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
			return errors.New("sha256 mismatch")
		}
	}
	return nil
}
