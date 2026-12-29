package snapper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type SyncOptions struct {
	DryRun      bool
	EmptyBaseID string
}

func (e *Engine) Sync(ctx context.Context, plan []PkgPlan, listRev int, now time.Time, dryRun bool) (Result, error) {
	return e.SyncWithOptions(ctx, plan, listRev, now, SyncOptions{DryRun: dryRun})
}

// SyncWithOptions 在同一把锁下读取前一份账本、提交并轮转。
// 预览只取共享锁，备份目录尚不存在时也不创建。
func (e *Engine) SyncWithOptions(ctx context.Context, plan []PkgPlan, listRev int, now time.Time, opts SyncOptions) (Result, error) {
	for _, pkg := range plan {
		for _, inc := range pkg.Includes {
			if err := CheckInclude(inc.Path, e.home, e.root); err != nil {
				return Result{}, err
			}
		}
	}
	dryRun := opts.DryRun
	var prev *Manifest
	unlock, err := e.lock(!dryRun)
	if err == nil {
		defer unlock()
		prev, err = e.latestManifest()
		if err != nil && !errors.Is(err, ErrNoSnapshot) {
			return Result{}, err
		}
	} else if !dryRun || !errors.Is(err, os.ErrNotExist) {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	tmpRoot := ""
	if !dryRun {
		tmpRoot, err = os.MkdirTemp(e.root, ".tmp-")
		if err != nil {
			return Result{}, fmt.Errorf("create staging dir: %w", err)
		}
		defer func() {
			if tmpRoot != "" {
				removeSnapshot(tmpRoot)
			}
		}()
	}

	// 洞跨包合并——洞优先于墙（重叠 scope 的执行语义，见 walker.excluded）。
	excludes := []string{}
	for _, pkg := range plan {
		excludes = append(excludes, pkg.Excludes...)
	}
	// 墙也展平，并按“更深者先走”排序：重叠时（宽墙目录 vs 深墙条目）
	// 具体身份先落账——scope 显式点名的私钥不会因 plan 顺序被宽墙的
	// 扫描抢记成“未确认”。互不重叠的墙顺序无关，排序对它们无影响。
	includes := []Include{}
	for _, pkg := range plan {
		includes = append(includes, pkg.Includes...)
	}
	slices.SortStableFunc(includes, func(a, b Include) int {
		return len(b.Path) - len(a.Path)
	})
	w := newWalker(ctx, e, tmpRoot, dryRun, excludes)
	for _, inc := range includes {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		w.walkInclude(inc)
	}

	// manifest 字段按路径排序：人可读，diff 与测试都拿到稳定序。
	slices.SortFunc(w.files, func(a, b FileEntry) int {
		return strings.Compare(a.Path, b.Path)
	})

	res := Result{
		Diff:          diffStats(prev, w.byPath),
		FloorIncluded: w.floorIncluded,
		SkippedError:  w.skipped,
		Warnings:      w.warnings,
		FilesTotal:    len(w.files),
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if prev != nil {
		res.PreviousSnapshotID = prev.SnapshotID
		if dryRun {
			v, err := e.verify(ctx, prev)
			if err != nil {
				return Result{}, err
			}
			res.VerificationErrors = v.Errors
		}
	}
	if len(w.skipped) > 0 {
		return res, nil
	}

	// 防止挂载丢失、误删清单等情况把唯一的备份清空。
	clearing := prev != nil && len(w.files) == 0 &&
		(len(prev.Files) > 0 || (len(prev.Directories) > 0 && len(w.dirs) == 0))
	if !dryRun && opts.EmptyBaseID != "" && !clearing {
		res.EmptyBlocked = true
		res.Warnings = append(res.Warnings, "empty_base_id only applies to an empty replacement; preview again")
		return res, nil
	}
	if clearing && (dryRun || opts.EmptyBaseID != prev.SnapshotID) {
		res.EmptyBlocked = true
		res.Warnings = append(res.Warnings, "would empty the snapshot; review deletions before providing empty_base_id")
		return res, nil
	}
	if dryRun {
		return res, nil
	}
	id, err := nextID(now, prev)
	if err != nil {
		return Result{}, err
	}
	dirs, err := w.finishDirectories()
	if err != nil {
		return Result{}, err
	}
	if err := saveManifest(filepath.Join(tmpRoot, "manifest.json"), &Manifest{
		SnapshotID:  id,
		CreatedAt:   now,
		ListRev:     listRev,
		Files:       w.files,
		Directories: dirs,
	}); err != nil {
		return Result{}, err
	}
	if err := syncDir(tmpRoot); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmpRoot, filepath.Join(e.root, id)); err != nil {
		return Result{}, fmt.Errorf("commit snapshot %s: %w", id, err)
	}
	tmpRoot = ""
	if err := syncDir(e.root); err != nil {
		return Result{}, err
	}

	// 提交之后才替换旧快照：失败不伤旧账的顺序保证。
	rotateWarns, err := e.rotate(id)
	if err != nil {
		return Result{}, err // 读快照目录失败是真实故障
	}
	res.Warnings = append(res.Warnings, rotateWarns...)

	res.SnapshotID = id
	return res, nil
}
