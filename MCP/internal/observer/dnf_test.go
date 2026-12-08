package observer

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// dnfQueryStub 只应答 rpm；Probe 用例单独构造 dnf / dnf5 stub。
func dnfQueryStub(out, errOut string, exit error) *stubExec {
	return &stubExec{run: func(name string, _ []string) ([]byte, []byte, error) {
		if name != "rpm" {
			return nil, nil, fmt.Errorf("unexpected command %q", name)
		}
		return []byte(out), []byte(errOut), exit
	}}
}

// exitCodeError 返回一个真实的 *exec.ExitError：dnf 的“退出 1 且
// stderr 为空”判定依赖退出码类型，不能用 errors.New 冒充。
func exitCodeError(t *testing.T, code int) error {
	t.Helper()
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", code)).Run()
	if err == nil {
		t.Fatalf("sh -c 'exit %d' unexpectedly succeeded", code)
	}
	return err
}

func TestDNFQueryAllInstalled(t *testing.T) {
	stub := dnfQueryStub("bash\t5.2.26-1.fc41\ncoreutils\t9.5-1.fc41\n", "", nil)

	got, err := newDNF(stub).Query(context.Background(), []string{"bash", "coreutils"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil", err)
	}
	assertStatuses(t, got, []PkgStatus{
		{Name: "bash", Installed: true, Version: "5.2.26-1.fc41"},
		{Name: "coreutils", Installed: true, Version: "9.5-1.fc41"},
	})
	if len(stub.calls) != 1 || !strings.HasPrefix(stub.calls[0], "rpm -q --qf ") {
		t.Fatalf("calls = %v, want one rpm -q --qf …", stub.calls)
	}
}

// 部分未装：rpm 退出 1、stderr 为空，未装消息在 stdout（无 tab）。
func TestDNFQueryPartialInstalled(t *testing.T) {
	stub := dnfQueryStub(
		"bash\t5.2.26-1.fc41\npackage htop is not installed\n",
		"", exitCodeError(t, 1),
	)

	got, err := newDNF(stub).Query(context.Background(), []string{"bash", "htop"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil（部分未装不是错误）", err)
	}
	assertStatuses(t, got, []PkgStatus{
		{Name: "bash", Installed: true, Version: "5.2.26-1.fc41"},
		{Name: "htop"},
	})
}

func TestDNFQueryAllMissing(t *testing.T) {
	stub := dnfQueryStub(
		"package htop is not installed\npackage neovim is not installed\n",
		"", exitCodeError(t, 1),
	)

	got, err := newDNF(stub).Query(context.Background(), []string{"htop", "neovim"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil（全部未装不是错误）", err)
	}
	assertStatuses(t, got, []PkgStatus{{Name: "htop"}, {Name: "neovim"}})
}

func TestDNFQueryRealError(t *testing.T) {
	stub := dnfQueryStub("", "error: rpmdb open failed\n", exitCodeError(t, 1))
	if _, err := newDNF(stub).Query(context.Background(), []string{"bash"}); err == nil {
		t.Fatal("Query() error = nil, want error（stderr 非空是真实错误）")
	}
}

// 退出码非 1（即使 stderr 为空）也是真实错误。
func TestDNFQueryNonOneExitIsError(t *testing.T) {
	stub := dnfQueryStub("", "", exitCodeError(t, 2))
	if _, err := newDNF(stub).Query(context.Background(), []string{"bash"}); err == nil {
		t.Fatal("Query() error = nil, want error（其他非零退出）")
	}
}

// multiarch 同名多行：任一命中即已装，版本取第一条。
func TestDNFQueryMultiarchDedup(t *testing.T) {
	stub := dnfQueryStub(
		"libfoo\t1.0-1.fc41\n"+
			"libfoo\t1.0-1.i686\n",
		"", nil,
	)

	got, err := newDNF(stub).Query(context.Background(), []string{"libfoo"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil", err)
	}
	assertStatuses(t, got, []PkgStatus{{Name: "libfoo", Installed: true, Version: "1.0-1.fc41"}})
}

func TestDNFQueryEmptyInputRunsNothing(t *testing.T) {
	stub := dnfQueryStub("", "", nil)
	got, err := newDNF(stub).Query(context.Background(), nil)
	if err != nil || got != nil {
		t.Fatalf("Query(nil) = %v, %v; want nil, nil", got, err)
	}
	if len(stub.calls) != 0 {
		t.Errorf("exec calls = %d, want 0", len(stub.calls))
	}
}

func TestDNFQueryEmptyNameRejectedBeforeAnyCommand(t *testing.T) {
	stub := dnfQueryStub("", "", nil)
	if _, err := newDNF(stub).Query(context.Background(), []string{"bash", ""}); err == nil {
		t.Fatal("Query() error = nil, want error")
	}
	if len(stub.calls) != 0 {
		t.Errorf("exec calls = %d, want 0", len(stub.calls))
	}
}

// dnf 在 → 直接用 dnf，不碰 dnf5。
func TestDNFProbeDNF(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		if name != "dnf" || len(args) != 1 || args[0] != "--version" {
			return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
		}
		return []byte("dnf 4.19.0\n"), nil, nil
	}}

	version, available, err := newDNF(stub).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	if !available || version != "dnf 4.19.0" {
		t.Errorf("Probe() = %q, %v; want dnf 4.19.0, true", version, available)
	}
	if len(stub.calls) != 1 || stub.calls[0] != "dnf --version" {
		t.Errorf("calls = %v, want only dnf --version", stub.calls)
	}
}

// dnf 缺、dnf5 在（Fedora 41+）→ available，版本来自 dnf5。
func TestDNFProbeDNF5Fallback(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		if len(args) != 1 || args[0] != "--version" {
			return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
		}
		switch name {
		case "dnf":
			return nil, nil, fmt.Errorf("exec dnf: %w", exec.ErrNotFound)
		case "dnf5":
			return []byte("dnf5 version 5.2.12.0\n"), nil, nil
		}
		return nil, nil, fmt.Errorf("unexpected command %q", name)
	}}

	version, available, err := newDNF(stub).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	if !available || version != "dnf5 version 5.2.12.0" {
		t.Errorf("Probe() = %q, %v; want dnf5 version, true", version, available)
	}
	if len(stub.calls) != 2 || stub.calls[0] != "dnf --version" || stub.calls[1] != "dnf5 --version" {
		t.Errorf("calls = %v, want dnf then dnf5", stub.calls)
	}
}

func TestDNFProbeBothMissing(t *testing.T) {
	stub := &stubExec{run: func(name string, _ []string) ([]byte, []byte, error) {
		return nil, nil, fmt.Errorf("exec %s: %w", name, exec.ErrNotFound)
	}}

	version, available, err := newDNF(stub).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe() error = %v, want nil", err)
	}
	if available || version != "" {
		t.Errorf("Probe() = %q, %v; want empty, false", version, available)
	}
}

// dnf 存在但执行失败（非 ErrNotFound）→ 真实错误，不回退 dnf5。
func TestDNFProbeRealError(t *testing.T) {
	stub := &stubExec{run: func(name string, _ []string) ([]byte, []byte, error) {
		return nil, []byte("error: broken\n"), errors.New("exit status 1")
	}}

	if _, _, err := newDNF(stub).Probe(context.Background()); err == nil {
		t.Fatal("Probe() error = nil, want error")
	}
	if len(stub.calls) != 1 {
		t.Errorf("calls = %v, want only dnf (no dnf5 fallback on real error)", stub.calls)
	}
}

func TestDNFProbeEmptyOutputIsError(t *testing.T) {
	stub := &stubExec{run: func(_ string, _ []string) ([]byte, []byte, error) {
		return nil, nil, nil
	}}
	if _, _, err := newDNF(stub).Probe(context.Background()); err == nil {
		t.Fatal("Probe() error = nil, want error for empty output")
	}
}
