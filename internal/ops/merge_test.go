package ops

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// tree lists every file under root as "rel=content" (folders as "rel/"), sorted.
func tree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			out = append(out, rel+"/")
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out = append(out, rel+"="+string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func wantTree(t *testing.T, root string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := tree(t, root); !slices.Equal(got, want) {
		t.Fatalf("tree of %s:\n got  %q\n want %q", root, got, want)
	}
}

// photos builds src/photos {shared=new, new.txt, sub/deep=new} and
// dst/photos {shared=old, keep.txt, sub/mine}.
func photos(t *testing.T) (src, dstDir string) {
	t.Helper()
	root := t.TempDir()
	src = filepath.Join(root, "src", "photos")
	dstDir = filepath.Join(root, "dst")
	mustMkdir(t, filepath.Join(src, "sub"))
	mustMkdir(t, filepath.Join(dstDir, "photos", "sub"))
	mustWrite(t, filepath.Join(src, "shared.txt"), "new")
	mustWrite(t, filepath.Join(src, "new.txt"), "n")
	mustWrite(t, filepath.Join(src, "sub", "deep.txt"), "d")
	mustWrite(t, filepath.Join(dstDir, "photos", "shared.txt"), "old")
	mustWrite(t, filepath.Join(dstDir, "photos", "keep.txt"), "k")
	mustWrite(t, filepath.Join(dstDir, "photos", "sub", "mine.txt"), "m")
	return src, dstDir
}

func TestMerge_OverwriteKeepsDestinationOnlyFiles(t *testing.T) {
	src, dst := photos(t)
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictOverwrite}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "photos/", "photos/sub/", "photos/keep.txt=k", "photos/shared.txt=new",
		"photos/new.txt=n", "photos/sub/deep.txt=d", "photos/sub/mine.txt=m")
	// The source is untouched by a copy.
	wantTree(t, src, "sub/", "shared.txt=new", "new.txt=n", "sub/deep.txt=d")
}

func TestMerge_SkipAddsOnlyMissingFiles(t *testing.T) {
	src, dst := photos(t)
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictSkip}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "photos/", "photos/sub/", "photos/keep.txt=k", "photos/shared.txt=old",
		"photos/new.txt=n", "photos/sub/deep.txt=d", "photos/sub/mine.txt=m")
}

func TestMerge_MoveRemovesSourceWhenEverythingMoved(t *testing.T) {
	src, dst := photos(t)
	if err := ExecuteTask(Task{Type: TaskMove, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictOverwrite}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "photos/", "photos/sub/", "photos/keep.txt=k", "photos/shared.txt=new",
		"photos/new.txt=n", "photos/sub/deep.txt=d", "photos/sub/mine.txt=m")
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("moved source folder should be gone, err=%v", err)
	}
}

func TestMerge_MoveWithSkipLeavesSkippedItemsInSource(t *testing.T) {
	src, dst := photos(t)
	if err := ExecuteTask(Task{Type: TaskMove, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictSkip}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "photos/", "photos/sub/", "photos/keep.txt=k", "photos/shared.txt=old",
		"photos/new.txt=n", "photos/sub/deep.txt=d", "photos/sub/mine.txt=m")
	// Only the skipped file stays behind; the emptied subfolder is removed.
	wantTree(t, src, "shared.txt=new")
}

func TestMerge_AskIsPerFileNotPerFolder(t *testing.T) {
	src, dst := photos(t)
	var asked []string
	err := ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictAsk},
		Control{Ask: func(c Conflict) (ConflictPolicy, error) {
			asked = append(asked, filepath.Base(c.Dst))
			return ConflictRename, nil // keep both
		}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{"shared.txt"}) {
		t.Fatalf("asked about %v, want only the colliding file", asked)
	}
	wantTree(t, dst, "photos/", "photos/sub/", "photos/keep.txt=k", "photos/shared.txt=old",
		"photos/shared (1).txt=new", "photos/new.txt=n", "photos/sub/deep.txt=d", "photos/sub/mine.txt=m")
}

func TestMerge_KeepBothOnTopLevelFolderMakesNumberedCopy(t *testing.T) {
	src, dst := photos(t)
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictRename}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "photos/", "photos/sub/", "photos/keep.txt=k", "photos/shared.txt=old", "photos/sub/mine.txt=m",
		"photos (1)/", "photos (1)/sub/", "photos (1)/shared.txt=new", "photos (1)/new.txt=n", "photos (1)/sub/deep.txt=d")
}

func TestMerge_FileCannotOverwriteFolder(t *testing.T) {
	root := t.TempDir()
	srcFile := filepath.Join(root, "src", "photos")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, filepath.Dir(srcFile))
	mustWrite(t, srcFile, "a file named like the folder")
	mustMkdir(t, filepath.Join(dst, "photos"))
	mustWrite(t, filepath.Join(dst, "photos", "keep.txt"), "k")
	err := ExecuteTask(Task{Type: TaskMove, Sources: []string{srcFile}, Target: dst, ConflictPolicy: ConflictOverwrite})
	if err == nil || !strings.Contains(err.Error(), "folder") {
		t.Fatalf("want a folder error, got %v", err)
	}
	wantTree(t, dst, "photos/", "photos/keep.txt=k")
	if _, err := os.Stat(srcFile); err != nil {
		t.Fatalf("source lost: %v", err)
	}
}

func TestMerge_FolderReplacesFileOnOverwrite(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "notes")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "a.txt"), "a")
	mustMkdir(t, dst)
	mustWrite(t, filepath.Join(dst, "notes"), "old file")
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictOverwrite}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "notes/", "notes/a.txt=a")
}

// The audit's retry scenario: a cross-device move copied everything but could not delete
// one source file, so the destination is complete and the source holds only that file.
// Retrying with Overwrite must merge, never replace the complete copy with the leftover.
func TestMerge_RetryAfterPartialMoveKeepsCompleteCopy(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "job")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "locked.txt"), "l")
	mustMkdir(t, filepath.Join(dst, "job"))
	for _, n := range []string{"a.txt", "b.txt", "locked.txt"} {
		mustWrite(t, filepath.Join(dst, "job", n), strings.TrimSuffix(n, ".txt")[:1])
	}
	if err := ExecuteTask(Task{Type: TaskMove, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictOverwrite}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "job/", "job/a.txt=a", "job/b.txt=b", "job/locked.txt=l")
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("source should be gone after the retry, err=%v", err)
	}
}

func TestMerge_SymlinkedDestinationFolderIsNotMergedInto(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	mustMkdir(t, outside)
	mustWrite(t, filepath.Join(outside, "secret.txt"), "s")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	if err := os.Symlink(outside, filepath.Join(dst, "photos")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	src := filepath.Join(root, "src", "photos")
	mustMkdir(t, src)
	mustWrite(t, filepath.Join(src, "secret.txt"), "overwritten?")
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictSkip}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "secret.txt")); string(b) != "s" {
		t.Fatalf("a symlinked folder must be treated as a file, not merged into: %q", b)
	}
}

func TestReplace_FailedSwapRestoresMovedSource(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("relies on Windows refusing to rename a file that is open")
	}
	root := t.TempDir()
	src := filepath.Join(root, "src", "a.txt")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, filepath.Dir(src))
	mustMkdir(t, dst)
	mustWrite(t, src, "new")
	mustWrite(t, filepath.Join(dst, "a.txt"), "old")
	f, err := os.Open(filepath.Join(dst, "a.txt")) // no FILE_SHARE_DELETE: renames fail
	if err != nil {
		t.Fatal(err)
	}
	err = ExecuteTask(Task{Type: TaskMove, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictOverwrite})
	f.Close()
	if err == nil {
		t.Skip("this Windows build allowed renaming an open file")
	}
	if b, rerr := os.ReadFile(src); rerr != nil || string(b) != "new" {
		t.Fatalf("source must be put back after a failed swap: %q %v (err %v)", b, rerr, err)
	}
	wantTree(t, dst, "a.txt=old")
}

func TestConflictNewer_OverwritesOnlyOlderFiles(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src", "d")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, src)
	mustMkdir(t, filepath.Join(dst, "d"))
	now := time.Now()
	write := func(p, data string, mod time.Time) {
		mustWrite(t, p, data)
		if err := os.Chtimes(p, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, "fresh.txt"), "new", now)
	write(filepath.Join(dst, "d", "fresh.txt"), "old", now.Add(-time.Hour))
	write(filepath.Join(src, "stale.txt"), "stale-incoming", now.Add(-time.Hour))
	write(filepath.Join(dst, "d", "stale.txt"), "kept", now)
	if err := ExecuteTask(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictNewer}); err != nil {
		t.Fatal(err)
	}
	wantTree(t, dst, "d/", "d/fresh.txt=new", "d/stale.txt=kept")
}

func TestAsk_ReceivesSizesAndTimes(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.txt")
	mustWrite(t, src, "12345")
	dst := filepath.Join(root, "dst")
	mustMkdir(t, dst)
	mustWrite(t, filepath.Join(dst, "a.txt"), "12")
	var got Conflict
	_ = ExecuteTaskWithControl(Task{Type: TaskCopy, Sources: []string{src}, Target: dst, ConflictPolicy: ConflictAsk},
		Control{Ask: func(c Conflict) (ConflictPolicy, error) { got = c; return ConflictSkip, nil }})
	if got.SrcSize != 5 || got.DstSize != 2 || got.SrcTime.IsZero() || got.DstTime.IsZero() || got.Dst != filepath.Join(dst, "a.txt") {
		t.Fatalf("conflict = %+v", got)
	}
	if (Conflict{SrcTime: time.Unix(10, 0), DstTime: time.Unix(5, 0)}).Resolve(ConflictNewer) != ConflictOverwrite ||
		(Conflict{SrcTime: time.Unix(5, 0), DstTime: time.Unix(10, 0)}).Resolve(ConflictNewer) != ConflictSkip ||
		(Conflict{}).Resolve(ConflictNewer) != ConflictSkip {
		t.Fatal("Resolve(newer) is wrong")
	}
}
