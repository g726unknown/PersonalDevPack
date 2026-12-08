package observer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// dnfQueryFormat 是 rpm 的目标式查询模板：只查给定名字，不扫全库。
// 已装行是“包名 \t 版本-发布号”；未装时 rpm 打印
// "package X is not installed"——没有 tab，解析时天然忽略。
const dnfQueryFormat = "%{NAME}\t%{VERSION}-%{RELEASE}\n"

// dnfBackend 是 Fedora / RHEL 系的原生包管理器后端。
type dnfBackend struct{ exec Execer }

// newDNF 返回挂载 ex 的 dnf 后端。
func newDNF(ex Execer) Manager { return &dnfBackend{exec: ex} }

func (*dnfBackend) ID() string { return "dnf" }

// Family 是 os-release 中属于 Fedora / RHEL 系的 ID/ID_LIKE 值。
// Rocky / Alma / CentOS 经 ID_LIKE=rhel 命中，Nobara 经 fedora 命中。
func (*dnfBackend) Family() []string { return []string{"fedora", "rhel"} }

// Probe 探查 dnf 是否可用及其版本。
//
// Fedora 41+ 默认 dnf5，RHEL 9 仍是 dnf4：先试 dnf，只有
// exec.ErrNotFound 才回退试 dnf5。两者都不在 → available=false, nil，
// 不可用不是错误。版本取首个非空行；空输出报错，不允许
// “可用但版本未知”。
func (d *dnfBackend) Probe(ctx context.Context) (string, bool, error) {
	cmd := "dnf"
	out, _, err := d.exec.Run(ctx, cmd, "--version")
	if err != nil {
		if !errors.Is(err, exec.ErrNotFound) {
			return "", false, fmt.Errorf("%s --version: %w", cmd, err)
		}
		cmd = "dnf5"
		out, _, err = d.exec.Run(ctx, cmd, "--version")
		if err != nil {
			if errors.Is(err, exec.ErrNotFound) {
				return "", false, nil
			}
			return "", false, fmt.Errorf("%s --version: %w", cmd, err)
		}
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line, true, nil
		}
	}
	return "", false, fmt.Errorf("%s --version: empty output", cmd)
}

// Query 查询 names 的安装状态，只读、不写任何状态。
//
// 一条 rpm -q 批量查：已装行是“包名 \t 版本-发布号”。
// 错误分类（以 CI 真实输出为准，首轮 Fedora 容器校准）：
//   - rpm 不存在：真实错误；
//   - 退出 1 且 stderr 为空：部分/全部包未装，不是错误；
//   - stderr 非空或其他非零退出：真实错误。
//
// 同名多行（x86_64 + i686）去重：任一命中即已装，版本取第一条。
// foreign 对 dnf 无意义，恒为 false。
func (d *dnfBackend) Query(ctx context.Context, names []string) ([]PkgStatus, error) {
	// 输入检查在一切命令之前：空输入零命令，空串拒绝而不静默丢弃。
	if len(names) == 0 {
		return nil, nil
	}
	if slices.Contains(names, "") {
		return nil, errors.New("dnf query: empty package name in input")
	}

	uniq := uniqueNames(names)
	args := append([]string{"-q", "--qf", dnfQueryFormat}, uniq...)
	out, errOut, err := d.exec.Run(ctx, "rpm", args...)
	if err != nil {
		var ee *exec.ExitError
		missingOnly := errors.As(err, &ee) && ee.ExitCode() == 1 && len(bytes.TrimSpace(errOut)) == 0
		if !missingOnly {
			return nil, fmt.Errorf("rpm -q: %w", err)
		}
		// 退出 1 + 空 stderr：未装消息在 stdout（无 tab），
		// 已装行照常解析；不是故障。
	}

	installed := parseDNFQuery(out)
	statuses := make([]PkgStatus, 0, len(uniq))
	for _, n := range uniq {
		st := PkgStatus{Name: n}
		if v, ok := installed[n]; ok {
			st.Installed = true
			st.Version = v
		}
		statuses = append(statuses, st)
	}
	return statuses, nil
}

// parseDNFQuery 解析 rpm -q 的输出：只有含 tab 的行是已装事实。
// 未装的 "package X is not installed" 没有 tab，天然被忽略。
// 同名多行（multiarch）保留第一条的版本，任一命中即已装。
func parseDNFQuery(out []byte) map[string]string {
	installed := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" {
			continue
		}
		if _, seen := installed[name]; seen {
			continue // multiarch：第一条已装行定版本
		}
		installed[name] = strings.TrimSpace(parts[1])
	}
	return installed
}
