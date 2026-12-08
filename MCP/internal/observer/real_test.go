package observer

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// loggingExecer 把每条真实命令的原始 stdout/stderr 打进测试日志：
// CI 首轮用这些字节校准解析器，失败时也能直接看到现实长什么样。
type loggingExecer struct{ t *testing.T }

func (l loggingExecer) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	out, errOut, err := (OSExecer{}).Run(ctx, name, args...)
	l.t.Logf("%s %s\nstdout:\n%s\nstderr:\n%s\nerror: %v",
		name, strings.Join(args, " "), out, errOut, err)
	return out, errOut, err
}

// containerExecer 把命令前缀成 docker run --rm <image>：
// 本机与 runner 都不安装目标发行版的包管理器，容器随命令销毁。
type containerExecer struct {
	t     *testing.T
	image string
}

func (c containerExecer) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	full := append([]string{"run", "--rm", c.image, name}, args...)
	out, errOut, err := (OSExecer{}).Run(ctx, "docker", full...)
	c.t.Logf("docker %s\nstdout:\n%s\nstderr:\n%s\nerror: %v",
		strings.Join(full, " "), out, errOut, err)
	return out, errOut, err
}

// TestRealApt 只在 Debian 系原生主机跑（CI 的 ubuntu-latest）。
// 默认跳过——本机不安装 apt，零残留。
func TestRealApt(t *testing.T) {
	if os.Getenv("PDP_REAL_PKG") != "apt" {
		t.Skip("set PDP_REAL_PKG=apt on a Debian-family host to run")
	}

	o := New(loggingExecer{t: t})
	statuses, err := o.QueryPackages(context.Background(),
		[]string{"bash", "pdp-real-package-does-not-exist"})
	if err != nil {
		t.Fatalf("QueryPackages() error = %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("len(statuses) = %d, want 2", len(statuses))
	}
	if s := statuses[0]; s.Name != "bash" || !s.Installed || s.Version == "" || s.Manager != "apt" {
		t.Errorf("bash = %+v, want installed with version, manager apt", s)
	}
	if s := statuses[1]; s.Name != "pdp-real-package-does-not-exist" || s.Installed || s.Version != "" {
		t.Errorf("missing = %+v, want not installed", s)
	}
}

// TestRealDnf 在 fedora 容器里回归 dnf / dnf5：
// 宿主是 Ubuntu runner，发行版身份必须显式传 os-release 字节。
func TestRealDnf(t *testing.T) {
	if os.Getenv("PDP_REAL_PKG") != "dnf" {
		t.Skip("set PDP_REAL_PKG=dnf with PDP_REAL_IMAGE to run")
	}
	image := os.Getenv("PDP_REAL_IMAGE")
	if image == "" {
		t.Fatal("PDP_REAL_IMAGE is required (e.g. fedora:latest)")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker is required for the dnf container regression: %v", err)
	}

	cex := containerExecer{t: t, image: image}
	sel, err := detectManager(context.Background(), cex, []byte("ID=fedora\n"))
	if err != nil {
		t.Fatalf("detectManager() error = %v", err)
	}
	if sel.Manager == nil || sel.Manager.ID() != "dnf" || !sel.Available {
		t.Fatalf("Selection = %+v, want dnf available in container", sel)
	}

	statuses, err := sel.Manager.Query(context.Background(),
		[]string{"bash", "pdp-real-package-does-not-exist"})
	if err != nil {
		t.Fatalf("dnf Query() error = %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("len(statuses) = %d, want 2", len(statuses))
	}
	if s := statuses[0]; s.Name != "bash" || !s.Installed || s.Version == "" {
		t.Errorf("bash = %+v, want installed with version", s)
	}
	if s := statuses[1]; s.Name != "pdp-real-package-does-not-exist" || s.Installed || s.Version != "" {
		t.Errorf("missing = %+v, want not installed", s)
	}
}

// TestRealPacman 在 archlinux 容器里回归 pacman：
// 宿主是 Ubuntu runner，发行版身份必须显式传 os-release 字节，
// 不能让宿主的 /etc/os-release 决定容器里用什么后端。
func TestRealPacman(t *testing.T) {
	if os.Getenv("PDP_REAL_PKG") != "pacman" {
		t.Skip("set PDP_REAL_PKG=pacman with PDP_REAL_IMAGE to run")
	}
	image := os.Getenv("PDP_REAL_IMAGE")
	if image == "" {
		t.Fatal("PDP_REAL_IMAGE is required (e.g. archlinux:base)")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker is required for the pacman container regression: %v", err)
	}

	cex := containerExecer{t: t, image: image}
	sel, err := detectManager(context.Background(), cex, []byte("ID=arch\n"))
	if err != nil {
		t.Fatalf("detectManager() error = %v", err)
	}
	if sel.Manager == nil || sel.Manager.ID() != "pacman" || !sel.Available {
		t.Fatalf("Selection = %+v, want pacman available in container", sel)
	}

	statuses, err := sel.Manager.Query(context.Background(),
		[]string{"bash", "pdp-real-package-does-not-exist"})
	if err != nil {
		t.Fatalf("pacman Query() error = %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("len(statuses) = %d, want 2", len(statuses))
	}
	if s := statuses[0]; s.Name != "bash" || !s.Installed || s.Version == "" {
		t.Errorf("bash = %+v, want installed with version", s)
	}
	if s := statuses[1]; s.Name != "pdp-real-package-does-not-exist" || s.Installed || s.Version != "" {
		t.Errorf("missing = %+v, want not installed", s)
	}
}
