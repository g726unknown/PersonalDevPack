package executor

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/g726unknown/pdp/internal/configpath"
	"github.com/g726unknown/pdp/internal/recorder"
	"github.com/g726unknown/pdp/internal/snapper"
)

// SyncInput 是 BackupSync 的调用参数。
type SyncInput = snapper.SyncOptions

// SyncResult 是 BackupSync 的输出。
// Snapshot 透传 snapper.Result（Facts / Inventory 直通的先例——
// 引擎结果本身就是给信封消费的形态）。
// NoScopeYet 保留结构化名单；同时已折进 Snapshot.Warnings
// （口径职责归 executor：提醒 LLM 该提起范围话题）。
type SyncResult struct {
	Snapshot   snapper.Result
	NoScopeYet []string // 从未讨论过范围的未移除条目
}

// BackupSync 把存档的备份范围判断快照到 backups——判断的消费。
//
// 它不探查（guardExec 负向断言的家族）：读的是存档，不是系统。
// plan 翻译的三条规则（#11 两态语义在执行侧的延续）：
//
//	Config == nil     → 不进 plan，进 NoScopeYet——nil 的语义就是
//	                     “LLM 该提起”，sync 是第二个提醒点；
//	Include == false  → 静默跳过——明确决定不打扰；
//	Include == true   → plan：scope 条目全都是显式（非显式只来自
//	                     引擎的目录展开）；~ 按注入的 home 展开。
//
// 错误语义：Load 失败、引擎失败 → 原样上抛（真实故障）；
// 引擎内部的保守语义（洞优先、源缺失、skipped_error）已就位，
// 本层不加翻译。
func (s *Service) BackupSync(ctx context.Context, in SyncInput) (SyncResult, error) {
	l, err := s.rec.Load(ctx)
	if err != nil {
		return SyncResult{}, err
	}

	plan := []snapper.PkgPlan{}
	noScope := []string{}

	for name, p := range l.Packages {
		if p.RemovedAt != nil {
			continue
		}
		if p.Config == nil {
			noScope = append(noScope, name)
			continue
		}
		pkg, err := s.translateScope(name, *p.Config)
		if err != nil {
			return SyncResult{}, err
		}
		if len(pkg.Includes) > 0 {
			plan = append(plan, pkg)
		}
	}
	slices.Sort(noScope) // map 遍历随机化，报告要确定性

	if len(l.Packages) == 0 && !in.DryRun {
		return SyncResult{}, fmt.Errorf("%w: cannot sync a missing or empty inventory", ErrInvalidInput)
	}
	res, err := s.snap.SyncWithOptions(ctx, plan, l.Revision, time.Now(), in)
	if err != nil {
		return SyncResult{}, err
	}
	if len(l.Packages) == 0 && res.PreviousSnapshotID != "" {
		res.Warnings = []string{"inventory missing or empty; recover it before syncing"}
	}
	if len(noScope) > 0 {
		res.Warnings = append(res.Warnings,
			fmt.Sprintf("no backup scope discussed yet for: %s", strings.Join(noScope, ", ")))
	}

	return SyncResult{Snapshot: res, NoScopeYet: noScope}, nil
}

// BackupManifest 透传快照引擎的当前账本。
// 资源 pdp://backup/manifest 的底料；ErrNoSnapshot 由资源层映射为
// “资源不存在”（首次 sync 前的合法状态）。
func (s *Service) BackupManifest(ctx context.Context) (*snapper.Manifest, error) {
	return s.snap.Current(ctx)
}

// 重新验证手工编辑的清单，并检查展开后重复或重叠的路径。
func (s *Service) translateScope(name string, sc recorder.Scope) (snapper.PkgPlan, error) {
	pkg := snapper.PkgPlan{Name: name}
	if err := sc.Validate(name); err != nil {
		return pkg, err
	}
	sc.Paths = slices.Clone(sc.Paths)
	for i, sp := range sc.Paths {
		abs, err := configpath.Expand(sp.Path, s.home)
		if err != nil {
			return pkg, fmt.Errorf("%w: %s: %v", recorder.ErrInvalidScope, name, err)
		}
		sc.Paths[i].Path = abs
		if sp.Action == recorder.ActionInclude {
			if err := snapper.CheckInclude(abs, s.home, s.rec.Dir()); err != nil {
				return pkg, fmt.Errorf("%w: %s: %v", recorder.ErrInvalidScope, name, err)
			}
			pkg.Includes = append(pkg.Includes, snapper.Include{Path: abs, Explicit: true})
		} else {
			pkg.Excludes = append(pkg.Excludes, abs)
		}
	}
	return pkg, sc.Validate(name)
}

func (s *Service) BackupVerify(ctx context.Context) (snapper.Verification, error) {
	return s.snap.Verify(ctx)
}
