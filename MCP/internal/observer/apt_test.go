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

// aptQueryStub 只应答 dpkg-query；调用参数由断言在 calls 上检查。
func aptQueryStub(out, errOut string, exit error) *stubExec {
	return &stubExec{run: func(name string, _ []string) ([]byte, []byte, error) {
		if name != "dpkg-query" {
			return nil, nil, fmt.Errorf("unexpected command %q", name)
		}
		return []byte(out), []byte(errOut), exit
	}}
}

func TestAptQueryAllInstalled(t *testing.T) {
	// fixture 是格式代表，不是 CI 原始日志：真实字节由 TestRealApt 在 Ubuntu 上承担，
	// 这里只保离线回归的可重复性。
	raw, err := os.ReadFile(filepath.Join("testdata", "apt_query_installed.txt"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	stub := aptQueryStub(string(raw), "", nil)

	got, err := newApt(stub).Query(context.Background(), []string{"bash", "curl"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil", err)
	}
	assertStatuses(t, got, []PkgStatus{
		{Name: "bash", Installed: true, Version: "5.2.21-2ubuntu4"},
		{Name: "curl", Installed: true, Version: "8.5.0-2ubuntu10.6"},
	})
	if len(stub.calls) != 1 {
		t.Fatalf("exec calls = %d, want 1（批量一条命令）: %v", len(stub.calls), stub.calls)
	}
	if !strings.HasPrefix(stub.calls[0], "dpkg-query -W -f=") {
		t.Errorf("call = %q, want dpkg-query -W -f=…", stub.calls[0])
	}
}

// 部分未装：dpkg-query 退出 1 但 stdout 有已装行，stderr 是
// "no packages found matching"——不是错误，未装者如实落空。
func TestAptQueryPartialInstalled(t *testing.T) {
	stub := aptQueryStub(
		"bash\t5.2.21-2ubuntu4\tii \n",
		"dpkg-query: no packages found matching htop\n",
		errors.New("exit status 1"),
	)

	got, err := newApt(stub).Query(context.Background(), []string{"bash", "htop"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil（部分未装不是错误）", err)
	}
	assertStatuses(t, got, []PkgStatus{
		{Name: "bash", Installed: true, Version: "5.2.21-2ubuntu4"},
		{Name: "htop"},
	})
}

func TestAptQueryAllMissing(t *testing.T) {
	stub := aptQueryStub(
		"",
		"dpkg-query: no packages found matching htop\n"+
			"dpkg-query: no packages found matching neovim\n",
		errors.New("exit status 1"),
	)

	got, err := newApt(stub).Query(context.Background(), []string{"htop", "neovim"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil（全部未装不是错误）", err)
	}
	assertStatuses(t, got, []PkgStatus{{Name: "htop"}, {Name: "neovim"}})
}

// rc = 已删除、仅剩配置：不算已装，版本不得带出来。
func TestAptQueryConfigFilesNotInstalled(t *testing.T) {
	stub := aptQueryStub("oldpkg\t1.0\trc \n", "", nil)

	got, err := newApt(stub).Query(context.Background(), []string{"oldpkg"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil", err)
	}
	assertStatuses(t, got, []PkgStatus{{Name: "oldpkg"}})
}

// hold 住的已装包：desired=h、current=i —— 已装。
// 旧实现看首位 i，会把 hi 误判为未装。
func TestAptQueryHeldInstalled(t *testing.T) {
	stub := aptQueryStub("heldpkg\t1.0\thi \n", "", nil)

	got, err := newApt(stub).Query(context.Background(), []string{"heldpkg"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil", err)
	}
	assertStatuses(t, got, []PkgStatus{{Name: "heldpkg", Installed: true, Version: "1.0"}})
}

// 已解包、未配置：desired=i、current=U —— 不是 Installed。
// 旧实现看首位 i，会把 iU 误判为已装。
func TestAptQueryUnpackedNotInstalled(t *testing.T) {
	stub := aptQueryStub("brokenpkg\t2.0\tiU \n", "", nil)

	got, err := newApt(stub).Query(context.Background(), []string{"brokenpkg"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil", err)
	}
	assertStatuses(t, got, []PkgStatus{{Name: "brokenpkg"}})
}

// multiarch 同名多行：任一已装即已装，版本取已装行，输出只一条。
func TestAptQueryMultiarchDedup(t *testing.T) {
	stub := aptQueryStub(
		"libfoo\t1.0\trc \n"+
			"libfoo\t1.1\tii \n",
		"", nil,
	)

	got, err := newApt(stub).Query(context.Background(), []string{"libfoo"})
	if err != nil {
		t.Fatalf("Query() error = %v, want nil", err)
	}
	assertStatuses(t, got, []PkgStatus{{Name: "libfoo", Installed: true, Version: "1.1"}})
}

func TestAptQueryEmptyInputRunsNothing(t *testing.T) {
	stub := aptQueryStub("", "", nil)
	got, err := newApt(stub).Query(context.Background(), nil)
	if err != nil || got != nil {
		t.Fatalf("Query(nil) = %v, %v; want nil, nil", got, err)
	}
	if len(stub.calls) != 0 {
		t.Errorf("exec calls = %d, want 0", len(stub.calls))
	}
}

func TestAptQueryEmptyNameRejectedBeforeAnyCommand(t *testing.T) {
	stub := aptQueryStub("", "", nil)
	if _, err := newApt(stub).Query(context.Background(), []string{"bash", ""}); err == nil {
		t.Fatal("Query() error = nil, want error")
	}
	if len(stub.calls) != 0 {
		t.Errorf("exec calls = %d, want 0", len(stub.calls))
	}
}

// 非 "no packages found matching" 的非零退出是真实错误，不吞。
func TestAptQueryRealErrorIsNotSwallowed(t *testing.T) {
	stub := aptQueryStub("", "dpkg-query: error: database is locked\n", errors.New("exit status 2"))
	if _, err := newApt(stub).Query(context.Background(), []string{"bash"}); err == nil {
		t.Fatal("Query() error = nil, want error")
	}
}

func TestAptProbeFirstNonEmptyLine(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		if name != "apt" || len(args) != 1 || args[0] != "--version" {
			return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
		}
		return []byte("\napt 2.7.14 (amd64)\nCopyright…\n"), nil, nil
	}}

	version, available, err := newApt(stub).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	if !available || version != "apt 2.7.14 (amd64)" {
		t.Errorf("Probe() = %q, %v; want first non-empty line, true", version, available)
	}
}

func TestAptProbeMissingIsNotAnError(t *testing.T) {
	stub := &stubExec{run: func(name string, _ []string) ([]byte, []byte, error) {
		return nil, nil, fmt.Errorf("exec %s: %w", name, exec.ErrNotFound)
	}}

	version, available, err := newApt(stub).Probe(context.Background())
	if err != nil {
		t.Fatalf("Probe() error = %v, want nil", err)
	}
	if available || version != "" {
		t.Errorf("Probe() = %q, %v; want empty, false", version, available)
	}
}

func TestAptProbeEmptyOutputIsError(t *testing.T) {
	stub := &stubExec{run: func(_ string, _ []string) ([]byte, []byte, error) {
		return nil, nil, nil
	}}
	if _, _, err := newApt(stub).Probe(context.Background()); err == nil {
		t.Fatal("Probe() error = nil, want error for empty output")
	}
}
