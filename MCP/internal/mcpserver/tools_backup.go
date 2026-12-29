package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/g726unknown/pdp/internal/executor"
	"github.com/g726unknown/pdp/internal/snapper"
)

// registerBackupTools 注册阶段三的工具：pdp_backup_sync（L1）。
// 刻意不设 IdempotentHint：重跑换新快照，是覆盖写不是幂等
// （scope_set 的同款裁定）。
func (a *api) registerBackupTools(s *mcp.Server) {
	mcp.AddTool(s,
		&mcp.Tool{
			Name: "pdp_backup_sync",
			Description: "Snapshot the archived backup scope into PDP_HOME/backups (single snapshot, replaces the previous one). " +
				"Faithful to the archive: include walls minus exclude holes; symlinks copied as links, never followed; " +
				"sensitive-floor hits inside includes ARE copied and reported in floor_included — discuss with the user, then keep or exclude+re-sync. " +
				"dry_run previews the diff and verifies the old snapshot without writing. A partial result never replaces the backup. The machine side is never touched. " +
				"This is also the way to answer \"has anything changed since the last backup?\" (dry_run). " +
				"Tell the user what will be synced before the first real call.",
		},
		a.backupSync,
	)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "pdp_backup_verify",
		Description: "Verify the current snapshot against its manifest without reading the original machine files. Check before restoring. Reports paths and failures only.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, a.backupVerify)
}

type backupSyncIn struct {
	EmptyBaseID string `json:"empty_base_id,omitempty" jsonschema:"Only to clear a nonempty snapshot after user confirmation: previous_snapshot_id from the dry run"`
	DryRun      bool   `json:"dry_run,omitempty" jsonschema:"true = show what would change without writing anything"`
}

type backupDiff struct {
	Added    int `json:"added"`
	Modified int `json:"modified"`
	Deleted  int `json:"deleted"`
}

type backupSyncOut struct {
	envelope
	PreviousSnapshotID string     `json:"previous_snapshot_id,omitempty"`
	VerificationErrors []string   `json:"verification_errors,omitempty"`
	SnapshotID         string     `json:"snapshot_id"` // dry_run 为空
	Diff               backupDiff `json:"diff"`
	FloorIncluded      []string   `json:"floor_included"` // 非 nil 空形态，老规矩
	SkippedError       []string   `json:"skipped_error"`
	FilesTotal         int        `json:"files_total"`
}

func (a *api) backupSync(ctx context.Context, _ *mcp.CallToolRequest, in backupSyncIn) (*mcp.CallToolResult, backupSyncOut, error) {
	res, err := a.svc.BackupSync(ctx, executor.SyncInput{DryRun: in.DryRun, EmptyBaseID: in.EmptyBaseID})
	if err != nil {
		if env, ok := mapErr(err); ok {
			return nil, backupSyncOut{envelope: env, FloorIncluded: []string{}, SkippedError: []string{}}, nil
		}
		return nil, backupSyncOut{}, err
	}

	snap := res.Snapshot
	out := backupSyncOut{
		SnapshotID:         snap.SnapshotID,
		PreviousSnapshotID: snap.PreviousSnapshotID,
		VerificationErrors: snap.VerificationErrors,
		Diff:               backupDiff{Added: snap.Diff.Added, Modified: snap.Diff.Modified, Deleted: snap.Diff.Deleted},
		FloorIncluded:      snap.FloorIncluded,
		SkippedError:       snap.SkippedError,
		FilesTotal:         snap.FilesTotal,
		Warnings:           snap.Warnings,
	}

	switch {
	case len(snap.SkippedError) > 0:
		out.Status = StatusPartial
		out.Summary = fmt.Sprintf("no snapshot committed: %d source or copy errors; diff is incomplete", len(snap.SkippedError))
	case len(snap.VerificationErrors) > 0:
		out.Status = StatusPartial
		out.Summary = fmt.Sprintf("dry-run: %d snapshot verification errors", len(snap.VerificationErrors))
	case snap.EmptyBlocked && !in.DryRun:
		out.Status = StatusRejected
		out.Summary = "refused to empty the snapshot; preview and confirm before retrying"
	case in.DryRun:
		out.Status = StatusOK
		out.Summary = fmt.Sprintf("dry-run: would snapshot %d files (+%d/±%d/-%d)",
			snap.FilesTotal, snap.Diff.Added, snap.Diff.Modified, snap.Diff.Deleted)
	default:
		out.Status = StatusOK
		out.Summary = fmt.Sprintf("snapshot %s: %d files (+%d/±%d/-%d)",
			snap.SnapshotID, snap.FilesTotal, snap.Diff.Added, snap.Diff.Modified, snap.Diff.Deleted)
	}
	return nil, out, nil
}

type backupVerifyIn struct{}
type backupVerifyOut struct {
	envelope
	SnapshotID         string   `json:"snapshot_id"`
	Checked            int      `json:"checked"`
	VerificationErrors []string `json:"verification_errors"`
}

func (a *api) backupVerify(ctx context.Context, _ *mcp.CallToolRequest, _ backupVerifyIn) (*mcp.CallToolResult, backupVerifyOut, error) {
	v, err := a.svc.BackupVerify(ctx)
	if errors.Is(err, snapper.ErrNoSnapshot) {
		return nil, backupVerifyOut{envelope: envelope{Status: StatusNotFound, Summary: "no snapshot yet"}, VerificationErrors: []string{}}, nil
	}
	if err != nil {
		return nil, backupVerifyOut{}, err
	}
	out := backupVerifyOut{SnapshotID: v.SnapshotID, Checked: v.Checked, VerificationErrors: v.Errors}
	out.Status = StatusOK
	if len(v.Errors) > 0 {
		out.Status = StatusPartial
	}
	out.Summary = fmt.Sprintf("snapshot %s: %d entries checked, %d errors", v.SnapshotID, v.Checked, len(v.Errors))
	return nil, out, nil
}
