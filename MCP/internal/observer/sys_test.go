package observer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 本文件复用 pacman_test.go 里的 stubExec（同一个测试包）。

func TestParseOSRelease(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "os-release"))
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	id, idLike, pretty, versionID := parseOSRelease(raw)
	if id != "arch" {
		t.Errorf("ID = %q, want %q", id, "arch")
	}
	if idLike != "" {
		t.Errorf("ID_LIKE = %q, want empty (样本无 ID_LIKE)", idLike)
	}
	if pretty != "Arch Linux" {
		t.Errorf("PRETTY_NAME = %q, want %q", pretty, "Arch Linux")
	}
	// 样本故意不含 VERSION_ID（滚动发行版）：空是事实，不是错误。
	if versionID != "" {
		t.Errorf("VERSION_ID = %q, want empty", versionID)
	}
}

func TestReadOSReleaseMissingFile(t *testing.T) {
	if _, err := readOSRelease(filepath.Join(t.TempDir(), "no-such-file")); err == nil {
		t.Fatal("readOSRelease() error = nil, want error")
	}
}

func TestPacmanVersionFindsBannerBehindLogo(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		if name != "pacman" || len(args) != 1 || args[0] != "--version" {
			return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
		}
		// 真机形状：首行带 ASCII logo，版本横幅不独占一行。
		return []byte(` .--.                  Pacman v6.1.0 - libalpm v15.0.0
/ _.-' .-.  .-.  .-.   Copyright (C) 2006-2026 Pacman Development Team
\  '-. '-'  '-'  '-'
 '--'
`), nil, nil
	}}

	got, available, err := newPacman(stub).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe() error = %v, want nil", err)
	}
	if !available {
		t.Error("available = false, want true")
	}
	if got != "Pacman v6.1.0 - libalpm v15.0.0" {
		t.Errorf("version = %q, want %q", got, "Pacman v6.1.0 - libalpm v15.0.0")
	}
}

func TestPacmanVersionNotInstalledIsNotAnError(t *testing.T) {
	stub := &stubExec{run: func(name string, _ []string) ([]byte, []byte, error) {
		return nil, nil, fmt.Errorf("exec %s: %w", name, exec.ErrNotFound)
	}}

	got, available, err := newPacman(stub).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe() error = %v, want nil", err)
	}
	if available {
		t.Error("available = true, want false")
	}
	if got != "" {
		t.Errorf("version = %q, want empty", got)
	}
}

func TestPacmanVersionRealErrorIsAnError(t *testing.T) {
	stub := &stubExec{run: func(_ string, _ []string) ([]byte, []byte, error) {
		return nil, []byte("error: something broke\n"), errors.New("exit status 1")
	}}

	if _, _, err := newPacman(stub).Probe(context.Background()); err == nil {
		t.Fatal("Probe() error = nil, want error")
	}
}

func TestPacmanVersionEmptyOutputIsAnError(t *testing.T) {
	stub := &stubExec{run: func(_ string, _ []string) ([]byte, []byte, error) {
		return nil, nil, nil
	}}

	if _, _, err := newPacman(stub).Probe(context.Background()); err == nil {
		t.Fatal("Probe() error = nil, want error for empty output")
	}
}

func TestPacmanVersionNoBannerIsAnError(t *testing.T) {
	// 有输出但没有版本横幅：不允许静默报成“可用但版本未知”。
	stub := &stubExec{run: func(_ string, _ []string) ([]byte, []byte, error) {
		return []byte("unexpected output without banner\n"), nil, nil
	}}

	if _, _, err := newPacman(stub).Probe(context.Background()); err == nil {
		t.Fatal("Probe() error = nil, want error for missing banner")
	}
}

func TestSystemInfoWithStub(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		switch name {
		case "uname":
			switch args[0] {
			case "-r":
				return []byte("6.12.1-arch1-1\n"), nil, nil
			case "-m":
				return []byte("x86_64\n"), nil, nil
			}
		case "pacman":
			return []byte("Pacman v6.1.0 - libalpm v15.0.0\nCopyright\n"), nil, nil
		}
		return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
	}}

	info, err := New(stub).systemInfo(context.Background(),
		[]byte("ID=arch\nPRETTY_NAME=\"Arch Linux\"\n"))
	if err != nil {
		t.Fatalf("systemInfo() error = %v, want nil", err)
	}
	if info.Kernel != "6.12.1-arch1-1" {
		t.Errorf("Kernel = %q, want %q", info.Kernel, "6.12.1-arch1-1")
	}
	if info.Arch != "x86_64" {
		t.Errorf("Arch = %q, want %q", info.Arch, "x86_64")
	}
	if !info.PackageManager.Available {
		t.Error("PackageManager.Available = false, want true")
	}
	if info.PackageManager.Name != "pacman" {
		t.Errorf("PackageManager.Name = %q, want pacman", info.PackageManager.Name)
	}
	if info.PackageManager.Version != "Pacman v6.1.0 - libalpm v15.0.0" {
		t.Errorf("PackageManager.Version = %q, want first line", info.PackageManager.Version)
	}
	// OS 字段来自注入的 os-release 字节：测试不依赖宿主的发行版身份。
	if info.OSID != "arch" {
		t.Errorf("OSID = %q, want arch", info.OSID)
	}
	if info.OSPrettyName != "Arch Linux" {
		t.Errorf("OSPrettyName = %q, want Arch Linux", info.OSPrettyName)
	}
	if info.UserName == "" {
		t.Error("UserName = empty, want non-empty")
	}
	if info.Home == "" {
		t.Error("Home = empty, want non-empty")
	}
}

func TestSystemInfoTrimsCommandOutput(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		switch name {
		case "uname":
			switch args[0] {
			case "-r":
				return []byte("  6.12.1-arch1-1  \n\n"), nil, nil
			case "-m":
				return []byte("\tx86_64\n"), nil, nil
			}
		case "pacman":
			return []byte("Pacman v6.1.0 - libalpm v15.0.0\n"), nil, nil
		}
		return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
	}}

	info, err := New(stub).systemInfo(context.Background(),
		[]byte("ID=arch\nPRETTY_NAME=\"Arch Linux\"\n"))
	if err != nil {
		t.Fatalf("systemInfo() error = %v, want nil", err)
	}
	if info.Kernel != "6.12.1-arch1-1" {
		t.Errorf("Kernel = %q, want trimmed %q", info.Kernel, "6.12.1-arch1-1")
	}
	if info.Arch != "x86_64" {
		t.Errorf("Arch = %q, want trimmed %q", info.Arch, "x86_64")
	}
}

func TestSystemInfoUnameFailureIsError(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		if name == "uname" && args[0] == "-r" {
			return nil, []byte("uname: broken\n"), errors.New("exit status 1")
		}
		return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
	}}

	if _, err := New(stub).systemInfo(context.Background(),
		[]byte("ID=arch\nPRETTY_NAME=\"Arch Linux\"\n")); err == nil {
		t.Fatal("systemInfo() error = nil, want error")
	}
}

// 卡 #19：ID_LIKE 是检测的第二个家族来源（Manjaro → arch）。
func TestParseOSReleaseIDLike(t *testing.T) {
	id, idLike, _, _ := parseOSRelease([]byte("ID=manjaro\nID_LIKE=\"arch\"\n"))
	if id != "manjaro" || idLike != "arch" {
		t.Errorf("ID/ID_LIKE = %q/%q, want manjaro/arch", id, idLike)
	}
}

// 卡 #19：没有受支持后端时 system_info 不报错——
// PackageManager 空、Warnings 空，其余事实照常。
func TestSystemInfoNoManager(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		switch name {
		case "uname":
			return []byte("6.12.1-arch1-1\n"), nil, nil
		case "pacman":
			return nil, nil, fmt.Errorf("exec pacman: %w", exec.ErrNotFound)
		case "apt":
			return nil, nil, fmt.Errorf("exec apt: %w", exec.ErrNotFound)
		case "dnf":
			return nil, nil, fmt.Errorf("exec dnf: %w", exec.ErrNotFound)
		case "dnf5":
			return nil, nil, fmt.Errorf("exec dnf5: %w", exec.ErrNotFound)
		}
		return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
	}}

	info, err := New(stub).systemInfo(context.Background(), []byte("ID=slackware\nPRETTY_NAME=\"Slackware\"\n"))
	if err != nil {
		t.Fatalf("systemInfo() error = %v, want nil（无后端不是错误）", err)
	}
	if info.OSID != "slackware" {
		t.Errorf("OSID = %q, want slackware", info.OSID)
	}
	if info.PackageManager != (PackageManagerInfo{}) {
		t.Errorf("PackageManager = %+v, want 零值（无可用后端）", info.PackageManager)
	}
	if len(info.Warnings) != 0 {
		t.Errorf("Warnings = %v, want empty（无后端是事实，不是选择歧义）", info.Warnings)
	}
}

// 卡 #19：os-release 无映射但探测到 pacman → 选中并给 warning，
// 选中哪个必须让用户看见。
func TestSystemInfoFallbackWarning(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		switch name {
		case "uname":
			return []byte("6.12.1-arch1-1\n"), nil, nil
		case "pacman":
			return []byte("Pacman v7.1.0 - libalpm v16.0.1\n"), nil, nil
		}
		return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
	}}

	info, err := New(stub).systemInfo(context.Background(), []byte("ID=slackware\nPRETTY_NAME=\"Slackware\"\n"))
	if err != nil {
		t.Fatalf("systemInfo() error = %v, want nil", err)
	}
	if info.PackageManager.Name != "pacman" || !info.PackageManager.Available {
		t.Errorf("PackageManager = %+v, want pacman available（回退选中）", info.PackageManager)
	}
	if len(info.Warnings) != 1 || !strings.Contains(info.Warnings[0], "selected pacman") {
		t.Errorf("Warnings = %v, want 回退选择 warning 点名 pacman", info.Warnings)
	}
}
