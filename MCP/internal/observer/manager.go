package observer

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Manager 是本机原生包管理器的只读查询后端。
// 一机一个后端参与记账：检测选中谁，包事实就只走谁。
type Manager interface {
	ID() string       // "pacman" / "apt" / "dnf"
	Family() []string // os-release 的 ID/ID_LIKE 命中值，如 ["arch"]
	Probe(ctx context.Context) (version string, available bool, err error)
	Query(ctx context.Context, names []string) ([]PkgStatus, error)
}

// ErrNoManager 表示本机没有可用的受支持包管理器。
// 这是事实，不是崩溃：system_info 照常回答其余问题；
// 三个需要包事实的用例（query / add / check）返回这个哨兵。
var ErrNoManager = errors.New("no supported package manager detected")

// Selection 是后端检测的结果。Manager 为 nil 表示没有可用后端；
// Version / Available 是被选中后端的 Probe 事实。
// Warning 只在选择过程需要解释时非空（回退探测、多后端歧义）——
// 选中哪个必须让用户看见，不静默。
type Selection struct {
	Manager   Manager
	Version   string
	Available bool
	Warning   string
}

// managerFactories 是注册表，顺序即回退探测顺序。
// 阶段五：pacman → apt → dnf；未注册的发行版按此顺序探测。
func managerFactories() []func(Execer) Manager {
	return []func(Execer) Manager{newPacman, newApt, newDNF}
}

// detectManager 按 os-release 的 ID / ID_LIKE 选择后端：
//
//  1. 命中 Family 的注册后端优先；多个命中取注册序第一个并给 warning；
//  2. 没有命中时按注册顺序 Probe，选第一个可用的，并给 warning；
//  3. 全不可用 → Selection 零值（Manager nil）。
//
// Probe 的“工具不存在”是 available=false, nil；其他错误原样上抛。
func detectManager(ctx context.Context, ex Execer, osRelease []byte) (Selection, error) {
	id, idLike, _, _ := parseOSRelease(osRelease)
	families := familySet(id, idLike)

	var matched []Manager
	for _, factory := range managerFactories() {
		m := factory(ex)
		if matchesFamily(families, m.Family()) {
			matched = append(matched, m)
		}
	}
	if len(matched) > 0 {
		sel := matched[0]
		version, available, err := sel.Probe(ctx)
		if err != nil {
			return Selection{}, fmt.Errorf("probe %s: %w", sel.ID(), err)
		}
		out := Selection{Manager: sel, Version: version, Available: available}
		if len(matched) > 1 {
			ids := make([]string, 0, len(matched))
			for _, m := range matched {
				ids = append(ids, m.ID())
			}
			out.Warning = fmt.Sprintf("multiple package managers match os-release (%s); selected %s",
				strings.Join(ids, ", "), sel.ID())
		}
		return out, nil
	}

	for _, factory := range managerFactories() {
		m := factory(ex)
		version, available, err := m.Probe(ctx)
		if err != nil {
			return Selection{}, fmt.Errorf("probe %s: %w", m.ID(), err)
		}
		if available {
			return Selection{
				Manager:   m,
				Version:   version,
				Available: true,
				Warning: fmt.Sprintf("os-release matched no known package manager; selected %s by probing",
					m.ID()),
			}, nil
		}
	}
	return Selection{}, nil
}

// familySet 把 os-release 的 ID 与 ID_LIKE 合成小写集合。
// ID_LIKE 按规范是空格分隔的多个值（如 "debian ubuntu"）。
func familySet(id, idLike string) map[string]bool {
	set := make(map[string]bool)
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" {
			set[v] = true
		}
	}
	add(id)
	for _, f := range strings.Fields(idLike) {
		add(f)
	}
	return set
}

// uniqueNames 去重并保留首次出现的顺序——查询输出顺序的稳定来源。
func uniqueNames(names []string) []string {
	seen := make(map[string]bool, len(names))
	uniq := make([]string, 0, len(names))
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			uniq = append(uniq, n)
		}
	}
	return uniq
}

// matchesFamily 报告后端的 Family 是否命中 os-release 集合。
func matchesFamily(families map[string]bool, family []string) bool {
	for _, f := range family {
		if families[strings.ToLower(f)] {
			return true
		}
	}
	return false
}

// QueryPackages 经检测到的原生后端查询 names 的安装状态。
//
// 空输入零命令；名单含空串在任何命令之前拒绝（与后端 Query 同口径）。
// 没有可用后端返回 ErrNoManager——不猜测、不静默降级到任何命令。
// 每次调用现检测：后端可能在会话期间被安装或卸载，事实要新。
// 返回前给每条 status 盖上选中后端的 id：source 翻译的唯一依据。
func (o *Observer) QueryPackages(ctx context.Context, names []string) ([]PkgStatus, error) {
	if len(names) == 0 {
		return nil, nil
	}
	if err := validateNames(names); err != nil {
		return nil, err
	}

	raw, err := readOSRelease(o.osReleasePath)
	if err != nil {
		return nil, err
	}
	sel, err := detectManager(ctx, o.exec, raw)
	if err != nil {
		return nil, err
	}
	if sel.Manager == nil {
		return nil, ErrNoManager
	}
	if !sel.Available {
		return nil, fmt.Errorf("%w: %s matched os-release but is not installed",
			ErrNoManager, sel.Manager.ID())
	}
	statuses, err := sel.Manager.Query(ctx, names)
	if err != nil {
		return nil, err
	}
	for i := range statuses {
		statuses[i].Manager = sel.Manager.ID()
	}
	return statuses, nil
}

// 只接受具体包名，避免命令选项、路径或查询通配符改变只读语义。
var ErrInvalidPackageName = errors.New("invalid package name")
var packageName = regexp.MustCompile(`^[A-Za-z0-9_+@][A-Za-z0-9_.+@-]*$`)

func validateNames(names []string) error {
	for _, name := range names {
		if !packageName.MatchString(name) {
			return fmt.Errorf("%w %q: use a plain name without options, patterns or architecture qualifiers", ErrInvalidPackageName, name)
		}
	}
	return nil
}
