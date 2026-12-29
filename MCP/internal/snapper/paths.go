package snapper

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/g726unknown/pdp/internal/configpath"
)

// 目录可能尚未创建。解析已有前缀，避免别名绕过状态目录检查。
func resolvedPath(path string) (string, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	suffix := ""
	for {
		resolved, err := filepath.EvalSymlinks(full)
		if err == nil {
			return filepath.Join(resolved, suffix), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || full == "/" {
			return "", err
		}
		suffix = filepath.Join(filepath.Base(full), suffix)
		full = filepath.Dir(full)
	}
}

// CheckInclude 在存档及每次同步时检查边界。末端链接只复制链接本身。
func CheckInclude(path, home, protected string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return fmt.Errorf("invalid backup root %q", path)
	}
	parent, err := resolvedPath(filepath.Dir(path))
	if err != nil {
		return err
	}
	src := filepath.Join(parent, filepath.Base(path))
	if filepath.IsAbs(home) {
		h, err := resolvedPath(home)
		if err != nil {
			return err
		}
		if configpath.Contains(path, filepath.Clean(home)) || configpath.Contains(src, h) {
			return fmt.Errorf("scope %q includes the entire home", path)
		}
	}
	dir, err := filepath.Abs(protected)
	if err != nil {
		return err
	}
	real, err := resolvedPath(dir)
	if err != nil {
		return err
	}
	if configpath.Contains(path, dir) || configpath.Contains(dir, path) || configpath.Contains(src, real) || configpath.Contains(real, src) {
		return fmt.Errorf("scope %q overlaps PDP storage", path)
	}
	return nil
}
