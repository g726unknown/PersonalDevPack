// Package observer 提供系统与包管理器的只读事实。
//
// 本包只报事实、不推导 source：“foreign → aur、未装 → unknown”这层
// 翻译属于 executor。后端按发行版检测（manager.go）——pacman 是
// Arch 系的实现；换 apt / dnf 时新增后端，翻译规则不动。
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

// PkgStatus 是对一个包名探查后的事实，字段都是原始事实。
// source 的推导不在这里，见包注释。
type PkgStatus struct {
	Name      string
	Installed bool
	Version   string // "name version" 的第二列
	Foreign   bool   // 在 -Qm 输出中命中
	Manager   string // 后端 id；由 Observer.QueryPackages 盖章，后端不填
}

// pacmanBackend 是 Arch 系的原生包管理器后端。
type pacmanBackend struct{ exec Execer }

// newPacman 返回挂载 ex 的 pacman 后端。
func newPacman(ex Execer) Manager { return &pacmanBackend{exec: ex} }

func (*pacmanBackend) ID() string { return "pacman" }

// Family 是 os-release 中属于 Arch 系的 ID/ID_LIKE 值。
// Manjaro 等派生版通常 ID_LIKE=arch，同样命中。
func (*pacmanBackend) Family() []string { return []string{"arch"} }

// Probe 探查 pacman 是否可用及其版本号。
//
// 不可用不是错误：exec.ErrNotFound → available=false, nil，
// 没有 pacman 的机器上 system_info 照样要能回答其余问题；
// 其他失败才是 error。空输出同样报 error：退出 0 却一个字不说，
// 不允许静默报成“可用但版本未知”。
func (p *pacmanBackend) Probe(ctx context.Context) (string, bool, error) {
	out, _, err := p.exec.Run(ctx, "pacman", "--version")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("pacman --version: %w", err)
	}
	v, ok := pacmanVersionLine(out)
	if !ok {
		return "", false, errors.New("pacman --version: no version banner found")
	}
	return v, true, nil
}

// Query 查询 names 的安装状态，只读、不写任何状态。
//
// 流程：输入检查（空输入不跑命令；空串拒绝）→ 去重保序 →
// pacman -Q <names...> 拿已安装与版本 → pacman -Qm 一次全量拿
// foreign 集合 → 组装。
//
// 错误分类：
//   - pacman 二进制不存在：errors.Is(err, exec.ErrNotFound) 为真；
//   - -Q 非零退出且 stderr 含 "was not found"：部分名字没装，不是错误；
//   - -Q 非零退出且 stderr 是别的内容：真实错误；
//   - -Qm 空 stderr 的非零退出：查询无结果（机器上没有 foreign 包），
//     不是错误；非空 stderr 才上报。
//
// "was not found" 是英文文本嗅探，脆弱，但 pacman 没有机器可读的替代；
// 文案变化时这里会把查询判为真实错误——宁误报，不误吞。
func (p *pacmanBackend) Query(ctx context.Context, names []string) ([]PkgStatus, error) {
	// 输入检查在一切命令之前：空输入零命令，空串拒绝而不静默丢弃。
	if len(names) == 0 {
		return nil, nil
	}
	if slices.Contains(names, "") {
		return nil, errors.New("pacman query: empty package name in input")
	}

	// 去重，保留首次出现的顺序。
	uniq := uniqueNames(names)

	// pacman -Q：一条命令查所有名字。
	qOut, qErrOut, err := p.exec.Run(ctx, "pacman", append([]string{"-Q"}, uniq...)...)
	if err != nil && !partialNotFound(qErrOut) {
		// 二进制不存在（exec.ErrNotFound）与其他真实故障都从这里上报：
		// 它们的 stderr 都不是 "was not found" 的形状。
		return nil, fmt.Errorf("pacman -Q: %w", err)
	}
	installed := parseNameVersion(qOut)

	// pacman -Qm：一次全量拿 foreign 名单，不逐包查。
	mOut, mErrOut, err := p.exec.Run(ctx, "pacman", "-Qm")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || len(bytes.TrimSpace(mErrOut)) > 0 {
			return nil, fmt.Errorf("pacman -Qm: %w", err)
		}
		// 走到这里是“空 stderr 的非零退出”：机器上没有 foreign 包，
		// 查询无结果，不是故障。
	}
	foreign := parseNameVersion(mOut)

	statuses := make([]PkgStatus, 0, len(uniq))
	for _, n := range uniq {
		st := PkgStatus{Name: n}
		if v, ok := installed[n]; ok {
			st.Installed = true
			st.Version = v
			if _, ok := foreign[n]; ok {
				st.Foreign = true
			}
		}
		statuses = append(statuses, st)
	}
	return statuses, nil
}

// partialNotFound 报告 stderr 是否是“部分包未找到”的形状。
//
// 依赖 pacman 的英文错误文案——而英文由 OSExecer 的 LC_ALL=C 保证
// （见 exec.go）：用户 locale 可能是任何语言，本补丁前中文环境下
// 这里的嗅探失效，“部分未安装”被整批误判为真实错误。
// 文案变化时这里会把查询判为真实错误——宁误报，不误吞。
func partialNotFound(stderr []byte) bool {
	return bytes.Contains(stderr, []byte("was not found"))
}

// parseNameVersion 解析 "name version" 行为 map。
// strings.Fields 后长度恰为 2 才采纳；空行与字段数不符的行忽略、
// 不影响其他行——pacman 输出受控，防御性解析不花成本。
func parseNameVersion(out []byte) map[string]string {
	m := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		m[f[0]] = f[1]
	}
	return m
}

// pacmanVersionLine 在 pacman --version 的输出里定位版本横幅。
// 真机首行是 " .--.      Pacman v7.1.0 - libalpm v16.0.1"——版本号
// 不独占一行，直接取首行会把 ASCII logo 一起带回来（真机探针纠正的
// 假设，stub 永远测不出来）。
// "Pacman v" 横幅本身不受 locale 影响——本地化的只是版权行。
func pacmanVersionLine(out []byte) (string, bool) {
	for line := range strings.SplitSeq(string(out), "\n") {
		if i := strings.Index(line, "Pacman v"); i >= 0 {
			return strings.TrimSpace(line[i:]), true
		}
	}
	return "", false
}
