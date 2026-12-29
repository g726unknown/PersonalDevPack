package snapper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func includePlan(path string) []PkgPlan {
	return []PkgPlan{{Name: "app", Includes: []Include{{Path: path, Explicit: true}}}}
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPartialKeepsPreviousAndRetry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000")
	}
	e, home, root := newTestEngine(t)
	dir := filepath.Join(home, "app")
	src := writeFile(t, dir, "blocked", "original")
	writeFile(t, dir, "other", "v1")
	plan := includePlan(dir)
	first := syncOK(t, e, plan, syncT0)
	requireOK(t, os.Chmod(src, 0))
	writeFile(t, dir, "other", "v2")
	partial := syncOK(t, e, plan, syncT1)
	if len(partial.SkippedError) != 1 || partial.SnapshotID != "" {
		t.Fatalf("partial sync committed: %+v", partial)
	}
	entries, err := os.ReadDir(root)
	requireOK(t, err)
	if len(entries) != 1 || entries[0].Name() != first.SnapshotID {
		t.Fatal("old snapshot lost or staging left behind")
	}
	v, err := e.Verify(t.Context())
	requireOK(t, err)
	if v.SnapshotID != first.SnapshotID || len(v.Errors) > 0 || v.Checked != 3 {
		t.Fatalf("old snapshot damaged: %+v", v)
	}
	requireOK(t, os.Chmod(src, 0644))
	retry := syncOK(t, e, plan, syncT2)
	if retry.SnapshotID == "" || retry.Diff.Modified != 1 {
		t.Fatalf("retry: %+v", retry)
	}
}

func TestEmptyRequiresCurrentID(t *testing.T) {
	e, home, _ := newTestEngine(t)
	dir := filepath.Join(home, "app")
	src := writeFile(t, dir, "a", "one")
	plan := includePlan(dir)
	first := syncOK(t, e, plan, syncT0)
	requireOK(t, os.Remove(src))
	for _, id := range []string{"", "stale"} {
		res, err := e.SyncWithOptions(t.Context(), plan, 1, syncT1, SyncOptions{EmptyBaseID: id})
		requireOK(t, err)
		if !res.EmptyBlocked || res.SnapshotID != "" || res.PreviousSnapshotID != first.SnapshotID || res.Diff.Deleted != 1 {
			t.Fatalf("not protected: %+v", res)
		}
	}
	res, err := e.SyncWithOptions(t.Context(), plan, 1, syncT1, SyncOptions{EmptyBaseID: first.SnapshotID})
	requireOK(t, err)
	if res.SnapshotID == "" || res.FilesTotal != 0 {
		t.Fatalf("confirmed: %+v", res)
	}
}

func TestSameSecondAndClockRollback(t *testing.T) {
	e, home, root := newTestEngine(t)
	seen := map[string]bool{}
	for i := range 13 {
		content := fmt.Sprint(i)
		src := writeFile(t, home, "config", content)
		now := syncT0
		if i == 12 {
			now = now.Add(-time.Hour)
		}
		res := syncOK(t, e, includePlan(src), now)
		m, err := e.Current(t.Context())
		requireOK(t, err)
		got, err := os.ReadFile(filepath.Join(root, res.SnapshotID, mirror(src)))
		requireOK(t, err)
		if seen[res.SnapshotID] || m.SnapshotID != res.SnapshotID || !m.CreatedAt.Equal(now) || string(got) != content || snapshotDirCount(t, e) != 1 {
			t.Fatalf("wrong snapshot for commit %d: %s", i, res.SnapshotID)
		}
		seen[res.SnapshotID] = true
	}
}

func TestConcurrentEngines(t *testing.T) {
	e, home, root := newTestEngine(t)
	plan := includePlan(writeFile(t, home, "config", "data"))
	const n = 12
	type outcome struct {
		id  string
		err error
	}
	results := make(chan outcome, n)
	for range n {
		go func() {
			res, err := New(root, home).Sync(t.Context(), plan, 7, syncT0, false)
			results <- outcome{res.SnapshotID, err}
		}()
	}
	ids := map[string]bool{}
	for range n {
		r := <-results
		if r.err != nil || r.id == "" || ids[r.id] {
			t.Errorf("unexpected commit: %q, %v", r.id, r.err)
		}
		ids[r.id] = true
	}
	entries, err := os.ReadDir(root)
	requireOK(t, err)
	v, err := e.Verify(t.Context())
	requireOK(t, err)
	if len(entries) != 1 || !strings.HasSuffix(v.SnapshotID, "-12") || len(v.Errors) > 0 {
		t.Fatalf("inconsistent snapshot: %+v, %v", v, entries)
	}
}

func TestDirectoryModeAndEmptyDirectories(t *testing.T) {
	e, home, root := newTestEngine(t)
	dir := filepath.Join(home, "app")
	empty := filepath.Join(dir, "empty")
	requireOK(t, os.MkdirAll(empty, 0700))
	writeFile(t, dir, "config", "x")
	requireOK(t, os.Chmod(empty, 0750))
	requireOK(t, os.Chmod(dir, 0500))
	t.Cleanup(func() { os.Chmod(dir, 0700) })
	plan := includePlan(dir)
	res := syncOK(t, e, plan, syncT0)
	for name, mode := range map[string]os.FileMode{"": 0700, mirror(dir): 0500, mirror(empty): 0750} {
		dest := filepath.Join(root, res.SnapshotID, name)
		fi, err := os.Stat(dest)
		requireOK(t, err)
		if !fi.IsDir() || fi.Mode().Perm() != mode {
			t.Fatalf("%s: %v", name, fi.Mode())
		}
	}
	requireOK(t, os.Chmod(filepath.Join(root, res.SnapshotID, mirror(empty)), 0700))
	v, err := e.Verify(t.Context())
	requireOK(t, err)
	if len(v.Errors) != 1 {
		t.Fatalf("directory mode change missed: %+v", v)
	}
	requireOK(t, os.Chmod(dir, 0700))
	res = syncOK(t, e, plan, syncT1)
	if len(res.Warnings) > 0 || snapshotDirCount(t, e) != 1 {
		t.Fatalf("rotation failed: %+v", res)
	}
}

func TestDiffPermissionsAndLinks(t *testing.T) {
	e, home, _ := newTestEngine(t)
	dir := filepath.Join(home, "app")
	f := writeFile(t, dir, "f", "abc")
	requireOK(t, os.Chmod(f, 0644))
	link := filepath.Join(dir, "link")
	requireOK(t, os.Symlink("f", link))
	plan := includePlan(dir)
	syncOK(t, e, plan, syncT0)
	requireOK(t, os.Chmod(f, 0600))
	requireOK(t, os.Remove(link))
	requireOK(t, os.Symlink("./f", link))
	res, err := e.Sync(t.Context(), plan, 2, syncT1, true)
	requireOK(t, err)
	if res.Diff.Modified != 2 || len(res.VerificationErrors) > 0 {
		t.Fatalf("dry run: %+v", res)
	}
	syncOK(t, e, plan, syncT1)
	requireOK(t, os.Remove(f))
	res = syncOK(t, e, plan, syncT2)
	if res.Diff.Modified != 1 || res.Diff.Deleted != 1 || res.SnapshotID == "" {
		t.Fatalf("broken link or deletion missed: %+v", res)
	}
}

func TestVerifyStoredDataIndependently(t *testing.T) {
	e, home, root := newTestEngine(t)
	dir := filepath.Join(home, "app")
	f := writeFile(t, dir, "a", "abc")
	g := writeFile(t, dir, "b", "123")
	link := filepath.Join(dir, "link")
	requireOK(t, os.Symlink("a", link))
	plan := includePlan(dir)
	first := syncOK(t, e, plan, syncT0)
	dest := func(src string) string { return filepath.Join(root, first.SnapshotID, mirror(src)) }
	requireOK(t, os.WriteFile(dest(f), []byte("xyz"), 0644))
	requireOK(t, os.Remove(dest(g)))
	requireOK(t, os.Remove(dest(link)))
	requireOK(t, os.Symlink("b", dest(link)))
	dry, err := e.Sync(t.Context(), plan, 1, syncT1, true)
	requireOK(t, err)
	if dry.Diff != (DiffStats{}) || len(dry.VerificationErrors) != 3 {
		t.Fatalf("unexpected dry-run: %+v", dry)
	}
	requireOK(t, os.Rename(dir, dir+".away"))
	v, err := e.Verify(t.Context())
	requireOK(t, err)
	if v.Checked != 4 || len(v.Errors) != 3 || !strings.Contains(v.Errors[0], "sha256") {
		t.Fatalf("verify: %+v", v)
	}
}

func TestCanceledSyncDoesNotReplace(t *testing.T) {
	e, home, _ := newTestEngine(t)
	plan := includePlan(writeFile(t, home, "config", "abc"))
	old := syncOK(t, e, plan, syncT0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := e.Sync(ctx, plan, 1, syncT1, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	m, err := e.Current(t.Context())
	requireOK(t, err)
	if m.SnapshotID != old.SnapshotID {
		t.Fatal("canceled sync committed")
	}
}
