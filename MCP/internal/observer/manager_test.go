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

// backendProbeStub 只应答检测 probe（pacman / apt --version），
// 由 available 决定谁存在。任何其他命令都算意外——检测层不该越界。
func backendProbeStub(available map[string]bool) *stubExec {
	return &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		if len(args) != 1 || args[0] != "--version" {
			return nil, nil, fmt.Errorf("unexpected %s %v", name, args)
		}
		switch name {
		case "pacman":
			if !available["pacman"] {
				return nil, nil, fmt.Errorf("exec pacman: %w", exec.ErrNotFound)
			}
			return []byte("Pacman v7.1.0 - libalpm v16.0.1\n"), nil, nil
		case "apt":
			if !available["apt"] {
				return nil, nil, fmt.Errorf("exec apt: %w", exec.ErrNotFound)
			}
			return []byte("apt 2.7.14 (amd64)\n"), nil, nil
		case "dnf":
			if !available["dnf"] {
				return nil, nil, fmt.Errorf("exec dnf: %w", exec.ErrNotFound)
			}
			return []byte("dnf 4.19.0\n"), nil, nil
		case "dnf5":
			if !available["dnf5"] {
				return nil, nil, fmt.Errorf("exec dnf5: %w", exec.ErrNotFound)
			}
			return []byte("dnf5 version 5.2.12.0\n"), nil, nil
		}
		return nil, nil, fmt.Errorf("unexpected command %q", name)
	}}
}

// writeTestOSRelease 把发行版身份落成临时文件：宿主是 Arch 还是
// Ubuntu 不该决定单测的检测结果。
func writeTestOSRelease(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "os-release")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write os-release: %v", err)
	}
	return path
}

// 卡 #19/#20：os-release 家族映射表。
// 命中家族时只 Probe 选中的后端，不探测其余后端。
func TestDetectManagerOSReleaseMapping(t *testing.T) {
	cases := []struct {
		name      string
		osRelease string
		available map[string]bool
		wantID    string
		wantProbe string
	}{
		{"arch", "ID=arch\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "pacman", "pacman --version"},
		{"manjaro-id-like", "ID=manjaro\nID_LIKE=arch\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "pacman", "pacman --version"},
		{"debian", "ID=debian\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "apt", "apt --version"},
		{"ubuntu", "ID=ubuntu\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "apt", "apt --version"},
		{"mint-id-like", "ID=linuxmint\nID_LIKE=ubuntu\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "apt", "apt --version"},
		{"fedora", "ID=fedora\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "dnf", "dnf --version"},
		{"rhel", "ID=rhel\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "dnf", "dnf --version"},
		{"rocky-id-like", "ID=rocky\nID_LIKE=rhel\n", map[string]bool{"pacman": true, "apt": true, "dnf": true}, "dnf", "dnf --version"},
		{"slackware-unregistered", "ID=slackware\n", map[string]bool{}, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := backendProbeStub(tc.available)
			sel, err := detectManager(context.Background(), stub, []byte(tc.osRelease))
			if err != nil {
				t.Fatalf("detectManager() error = %v", err)
			}
			if tc.wantID == "" {
				if sel.Manager != nil || sel.Available {
					t.Errorf("Selection = %+v, want 无后端", sel)
				}
				// 无映射时按注册序探测：pacman → apt → dnf（dnf 缺再试 dnf5）。
				want := []string{"pacman --version", "apt --version", "dnf --version", "dnf5 --version"}
				if len(stub.calls) != len(want) {
					t.Fatalf("probe calls = %v, want %v（注册序回退）", stub.calls, want)
				}
				for i := range want {
					if stub.calls[i] != want[i] {
						t.Errorf("probe calls = %v, want %v", stub.calls, want)
						break
					}
				}
				return
			}
			if sel.Manager == nil {
				t.Fatal("Manager = nil, want 映射命中的后端")
			}
			if sel.Manager.ID() != tc.wantID {
				t.Errorf("Manager.ID() = %q, want %q", sel.Manager.ID(), tc.wantID)
			}
			if !sel.Available {
				t.Errorf("Selection = %+v, want available", sel)
			}
			if len(stub.calls) != 1 || stub.calls[0] != tc.wantProbe {
				t.Errorf("probe calls = %v, want 只探测 %q（命中者）", stub.calls, tc.wantProbe)
			}
			if sel.Warning != "" {
				t.Errorf("Warning = %q, want empty（os-release 直接命中不叫歧义）", sel.Warning)
			}
		})
	}
}

// 映射到 pacman 但二进制缺失：available=false，不是错误，
// 也不回退去猜 apt（映射是权威，机器坏了就说坏了）。
func TestDetectManagerMatchedButMissing(t *testing.T) {
	stub := backendProbeStub(map[string]bool{"apt": true})
	sel, err := detectManager(context.Background(), stub, []byte("ID=arch\n"))
	if err != nil {
		t.Fatalf("detectManager() error = %v, want nil（工具不存在不是错误）", err)
	}
	if sel.Manager == nil || sel.Manager.ID() != "pacman" {
		t.Fatalf("Manager = %+v, want pacman（映射事实仍要报告）", sel.Manager)
	}
	if sel.Available {
		t.Error("Available = true, want false")
	}
	if len(stub.calls) != 1 || stub.calls[0] != "pacman --version" {
		t.Errorf("probe calls = %v, want 只探测 pacman（不回退）", stub.calls)
	}
}

// os-release 无映射时按注册序回退探测，选中者带 warning。
func TestDetectManagerFallbackProbe(t *testing.T) {
	cases := []struct {
		name      string
		available map[string]bool
		wantID    string
		wantCalls []string
	}{
		{
			name:      "pacman-first",
			available: map[string]bool{"pacman": true, "apt": true, "dnf": true},
			wantID:    "pacman",
			wantCalls: []string{"pacman --version"},
		},
		{
			name:      "apt-after-pacman-missing",
			available: map[string]bool{"apt": true, "dnf": true},
			wantID:    "apt",
			wantCalls: []string{"pacman --version", "apt --version"},
		},
		{
			name:      "dnf-after-pacman-apt-missing",
			available: map[string]bool{"dnf": true},
			wantID:    "dnf",
			wantCalls: []string{"pacman --version", "apt --version", "dnf --version"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := backendProbeStub(tc.available)
			sel, err := detectManager(context.Background(), stub, []byte("ID=slackware\n"))
			if err != nil {
				t.Fatalf("detectManager() error = %v", err)
			}
			if sel.Manager == nil || sel.Manager.ID() != tc.wantID || !sel.Available {
				t.Fatalf("Selection = %+v, want %s available（回退探测）", sel, tc.wantID)
			}
			if !strings.Contains(sel.Warning, "selected "+tc.wantID) {
				t.Errorf("Warning = %q, want 点名 %s", sel.Warning, tc.wantID)
			}
			if len(stub.calls) != len(tc.wantCalls) {
				t.Fatalf("probe calls = %v, want %v", stub.calls, tc.wantCalls)
			}
			for i := range tc.wantCalls {
				if stub.calls[i] != tc.wantCalls[i] {
					t.Errorf("probe calls = %v, want %v", stub.calls, tc.wantCalls)
					break
				}
			}
		})
	}
}

// 全不可用 → 零值 Selection（没有受支持后端）。
func TestDetectManagerNoBackend(t *testing.T) {
	stub := backendProbeStub(map[string]bool{})
	sel, err := detectManager(context.Background(), stub, []byte("ID=slackware\n"))
	if err != nil {
		t.Fatalf("detectManager() error = %v", err)
	}
	if sel.Manager != nil || sel.Available || sel.Version != "" || sel.Warning != "" {
		t.Errorf("Selection = %+v, want 零值", sel)
	}
	if len(stub.calls) != 4 {
		t.Errorf("probe calls = %v, want 注册序探测全部四个命令（含 dnf5 回退）", stub.calls)
	}
}

// 统一入口在没有可用后端时返回 ErrNoManager，
// 且不落到任何查询命令（-Q / -Qm / dpkg-query）。
func TestQueryPackagesNoManager(t *testing.T) {
	stub := backendProbeStub(map[string]bool{})
	o := NewWithOSRelease(stub, writeTestOSRelease(t, "ID=slackware\n"))
	_, err := o.QueryPackages(context.Background(), []string{"neovim"})
	if !errors.Is(err, ErrNoManager) {
		t.Fatalf("QueryPackages() error = %v, want ErrNoManager", err)
	}
	for _, call := range stub.calls {
		if strings.Contains(call, " -Q") || strings.HasPrefix(call, "dpkg-query") {
			t.Errorf("无后端时仍执行了查询命令: %q", call)
		}
	}
}

// QueryPackages 必须把选中后端的 id 盖到每条 status 上——
// source 翻译只认这个字段。
func TestQueryPackagesStampsManager(t *testing.T) {
	stub := &stubExec{run: func(name string, args []string) ([]byte, []byte, error) {
		switch name {
		case "apt":
			if len(args) != 1 || args[0] != "--version" {
				return nil, nil, fmt.Errorf("unexpected apt %v", args)
			}
			return []byte("apt 2.7.14 (amd64)\n"), nil, nil
		case "dpkg-query":
			return []byte("bash\t5.2.21-2ubuntu4\tii \n"), nil, nil
		}
		return nil, nil, fmt.Errorf("unexpected command %q", name)
	}}
	o := NewWithOSRelease(stub, writeTestOSRelease(t, "ID=ubuntu\nPRETTY_NAME=\"Ubuntu\"\n"))

	got, err := o.QueryPackages(context.Background(), []string{"bash"})
	if err != nil {
		t.Fatalf("QueryPackages() error = %v", err)
	}
	assertStatuses(t, got, []PkgStatus{{
		Name: "bash", Installed: true, Version: "5.2.21-2ubuntu4", Manager: "apt",
	}})
}

func TestInvalidNamesNeverRunCommands(t *testing.T) {
	for _, name := range []string{"-a", "--version", "x\ny", "a b", "x\x00y", "/app", "pkg*", "pkg?", "pkg[0]"} {
		stub := &stubExec{run: func(string, []string) ([]byte, []byte, error) { t.Fatal("unexpected command"); return nil, nil, nil }}
		names := []string{"bash", name}
		if _, err := New(stub).QueryPackages(t.Context(), names); !errors.Is(err, ErrInvalidPackageName) {
			t.Fatalf("accepted %q: %v", name, err)
		}
		for _, factory := range managerFactories() {
			if _, err := factory(stub).Query(t.Context(), names); !errors.Is(err, ErrInvalidPackageName) {
				t.Fatalf("backend accepted %q: %v", name, err)
			}
		}
	}
}

func TestLiteralPackageArguments(t *testing.T) {
	for _, factory := range managerFactories() {
		stub := &stubExec{run: func(cmd string, args []string) ([]byte, []byte, error) {
			if args[0] != "-Qm" && !strings.HasSuffix(strings.Join(args, " "), "-- gcc-c++ libfoo.so") {
				t.Errorf("%s: missing option terminator in %v", cmd, args)
			}
			return nil, nil, nil
		}}
		if _, err := factory(stub).Query(t.Context(), []string{"gcc-c++", "libfoo.so"}); err != nil {
			t.Fatal(err)
		}
	}
}
