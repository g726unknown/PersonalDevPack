// Package configpath 统一探查、范围存档与同步的路径语法。
package configpath

import (
	"fmt"
	"path/filepath"
	"strings"
)

func Valid(p string) bool {
	return !strings.ContainsRune(p, 0) && (filepath.IsAbs(p) || p == "~" || strings.HasPrefix(p, "~/"))
}

func Expand(p, home string) (string, error) {
	if !Valid(p) {
		return "", fmt.Errorf("invalid path %q: expected an absolute path or ~/", p)
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("cannot expand %q without an absolute HOME", p)
	}
	if p == "~" {
		return filepath.Clean(home), nil
	}
	return filepath.Join(home, p[2:]), nil
}

func Contains(parent, path string) bool {
	return parent == "/" || parent == path || strings.HasPrefix(path, parent+"/")
}
