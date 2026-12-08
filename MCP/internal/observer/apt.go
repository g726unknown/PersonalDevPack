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

// aptQueryFormat 是 dpkg-query 的字段模板：
// 包名 \t 版本 \t 状态缩写。状态缩写是三位：
//
//	desired action（u/i/h/r/p） + current status + error
//
// 第二位 'i' 才是 Installed：
//
//	ii / hi  → 已安装（h 只是 desired hold，不影响当前已装）
//	iU       → 已解包、未配置，不算已装
//	rc       → 已删除、仅剩配置，不算已装
//
// 传参不经过 shell，所以在 Go 字符串里直接写字面量制表符与换行，
// 不加 shell 的引号。
const aptQueryFormat = "-f=${Package}\t${Version}\t${db:Status-Abbrev}\n"

// aptBackend 是 Debian 系的原生包管理器后端。
type aptBackend struct{ exec Execer }

// newApt 返回挂载 ex 的 apt 后端。
func newApt(ex Execer) Manager { return &aptBackend{exec: ex} }

func (*aptBackend) ID() string { return "apt" }

// Family 是 os-release 中属于 Debian 系的 ID/ID_LIKE 值。
// Linux Mint 等派生版通常经 ID_LIKE=ubuntu 命中。
func (*aptBackend) Family() []string { return []string{"debian", "ubuntu"} }

// Probe 探查 apt 是否可用及其版本。
// 不可用不是错误：exec.ErrNotFound → available=false, nil。
// 版本取 apt --version 的首个非空行；空输出报错，不允许
// “可用但版本未知”。
func (a *aptBackend) Probe(ctx context.Context) (string, bool, error) {
	out, _, err := a.exec.Run(ctx, "apt", "--version")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("apt --version: %w", err)
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line, true, nil
		}
	}
	return "", false, errors.New("apt --version: empty output")
}

// Query 查询 names 的安装状态，只读、不写任何状态。
//
// 一条 dpkg-query -W 批量查：输出每行“包名 \t 版本 \t 状态缩写”。
// 错误分类：
//   - dpkg-query 不存在：真实错误（检测层应已挡住；
//     直接调用后端时仍要如实上报）；
//   - 非零退出且 stderr 含 "no packages found matching"：
//     部分或全部名字没装，不是错误，按 stdout 已有的行组装；
//   - 其他非零退出：真实错误。
//
// 同名多行（multiarch）去重：任一行为 i 即已装，版本取第一条已装行。
// foreign 对 apt 无意义，恒为 false。
//
// 英文嗅探依赖 OSExecer 的 LC_ALL=C（见 exec.go）：
// 用户 locale 可能是任何语言，绕过 OSExecer 会让这段判断失效。
func (a *aptBackend) Query(ctx context.Context, names []string) ([]PkgStatus, error) {
	// 输入检查在一切命令之前：空输入零命令，空串拒绝而不静默丢弃。
	if len(names) == 0 {
		return nil, nil
	}
	if slices.Contains(names, "") {
		return nil, errors.New("apt query: empty package name in input")
	}

	uniq := uniqueNames(names)
	args := append([]string{"-W", aptQueryFormat}, uniq...)
	out, errOut, err := a.exec.Run(ctx, "dpkg-query", args...)
	if err != nil && !aptPartialNotFound(errOut) {
		return nil, fmt.Errorf("dpkg-query: %w", err)
	}

	rows := parseAptQuery(out)
	statuses := make([]PkgStatus, 0, len(uniq))
	for _, n := range uniq {
		st := PkgStatus{Name: n}
		if row, ok := rows[n]; ok && row.installed {
			st.Installed = true
			st.Version = row.version
		}
		statuses = append(statuses, st)
	}
	return statuses, nil
}

// aptPartialNotFound 报告 stderr 是否是“部分/全部包未找到”的形状。
// 与 pacman 的 "was not found" 同理：英文文案由 LC_ALL=C 保证。
func aptPartialNotFound(stderr []byte) bool {
	return bytes.Contains(stderr, []byte("no packages found matching"))
}

// aptRow 是 dpkg-query 一行的事实。
type aptRow struct {
	installed bool
	version   string
}

// parseAptQuery 解析 dpkg-query 的输出为 map。
// 字段数不为 3 的行忽略，不影响其他行——输出受控，
// 防御性解析不花成本。同名多行按“任一已装即已装”合并。
func parseAptQuery(out []byte) map[string]aptRow {
	rows := make(map[string]aptRow)
	for line := range strings.SplitSeq(string(out), "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" {
			continue
		}
		version := strings.TrimSpace(parts[1])
		status := strings.TrimSpace(parts[2])
		// 三位缩写：desired / current / error。第二位 'i' 才是 Installed——
		// hi 是 hold 住的已装包，iU 是解包未配置，二者不能看首位。
		installed := len(status) >= 2 && status[1] == 'i'

		cur, seen := rows[name]
		switch {
		case !seen:
			rows[name] = aptRow{installed: installed, version: version}
		case installed && !cur.installed:
			// multiarch：先落到 rc / un 行，后面又出现 i 行——以已装为准。
			rows[name] = aptRow{installed: true, version: version}
		}
	}
	return rows
}
