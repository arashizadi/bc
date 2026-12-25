package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrCanceled is returned when an operation is canceled through its context.
var ErrCanceled = errors.New("operation canceled")

// Progress reports byte/item progress for a running task.
type Progress struct {
	Current    string
	DoneBytes  int64
	TotalBytes int64
	DoneItems  int
	TotalItems int
}

// Control carries optional cancellation, pause, progress, and conflict hooks for task execution.
type Control struct {
	Ctx      context.Context
	Pause    *PauseGate
	Progress func(Progress)
	// Ask resolves a conflict when the task policy is ConflictAsk. Returning ConflictAsk or "" skips.
	Ask func(c Conflict) (ConflictPolicy, error)
	// Done is called after each of the task's own sources has been placed or skipped, so a
	// failed task can be retried for the sources that did not finish.
	Done func(src string)
	// Verify re-reads every copied file and compares SHA-256 hashes of source and copy.
	Verify bool
	// Placed reports a task's own item that landed at a path that did not exist before (no
	// merge, no overwrite), which makes it undoable.
	Placed func(src, dst string)
	// Note reports something the user should know although the task goes on (or is done).
	Note func(text string)
}

type runner struct {
	ctl Control
	// mu guards progress and lastEmit: small files are copied by several goroutines.
	mu       sync.Mutex
	progress Progress
	lastEmit time.Time
	// syncWrites flushes copied files (and, on Unix, their folders) to disk before a move
	// deletes the source, so a power cut cannot lose both copies.
	syncWrites bool
	noteMu     sync.Mutex
}

// with updates the progress under the lock.
func (r *runner) with(f func(p *Progress)) {
	r.mu.Lock()
	f(&r.progress)
	r.mu.Unlock()
}

// addBytes records n more bytes done and reports progress (rate-limited).
func (r *runner) addBytes(n int64) {
	r.mu.Lock()
	r.progress.DoneBytes += n
	r.mu.Unlock()
	r.emit(false)
}

func newRunner(ctl Control) *runner {
	if ctl.Ctx == nil {
		ctl.Ctx = context.Background()
	}
	return &runner{ctl: ctl}
}

// ExecuteTask executes a queued copy or move task with conflict policy handling.
func ExecuteTask(task Task) error {
	return ExecuteTaskWithControl(task, Control{})
}

// ExecuteTaskWithControl executes a task honoring cancellation, pause, progress, and ask hooks.
//
// Conflicts follow file-manager conventions: when a folder already exists at the
// destination, the two folders are merged and the conflict policy applies to each
// colliding file. Items that exist only at the destination are never removed. "Keep both"
// on a top-level item creates a numbered sibling ("photos (1)") instead of merging.
func ExecuteTaskWithControl(task Task, ctl Control) error {
	r := newRunner(ctl)
	policy := task.ConflictPolicy
	if policy == "" {
		policy = ConflictSkip
	}
	if task.Type != TaskCopy && task.Type != TaskMove {
		return fmt.Errorf("unsupported task type %q", task.Type)
	}
	for _, src := range task.Sources {
		if err := ValidateSource(src); err != nil {
			return err
		}
	}
	r.with(func(p *Progress) { p.TotalItems = len(task.Sources) })
	// The total size is summed by a second goroutine while copying starts, instead of
	// walking every tree twice before the first byte moves.
	sized := make(chan struct{})
	sizeCtx, stopSizing := context.WithCancel(r.ctl.Ctx)
	go func() {
		defer close(sized)
		var total int64
		for _, src := range task.Sources {
			total += treeSize(sizeCtx, src)
		}
		if sizeCtx.Err() == nil {
			r.with(func(p *Progress) { p.TotalBytes = total })
		}
	}()
	defer func() { stopSizing(); <-sized; r.emit(true) }()
	realTarget := RealPath(task.Target)
	for _, src := range task.Sources {
		if err := r.checkpoint(); err != nil {
			return err
		}
		dst := filepath.Join(task.Target, filepath.Base(src))
		if SamePath(src, dst) {
			// Copying into the same folder with "keep both" makes a numbered duplicate.
			if task.Type != TaskCopy || policy != ConflictRename {
				return fmt.Errorf("source and destination are the same: %s", src)
			}
		} else if IsWithin(src, task.Target) || isRealDir(src) && IsWithin(RealPath(src), realTarget) {
			return fmt.Errorf("cannot %s %s into itself", task.Type, src)
		}
		r.with(func(p *Progress) { p.Current = src })
		r.emit(true)
		if err := r.place(task.Type, src, dst, policy, true); err != nil {
			return err
		}
		r.with(func(p *Progress) { p.DoneItems++ })
		r.emit(true)
		if r.ctl.Done != nil {
			r.ctl.Done(src)
		}
	}
	return nil
}

// place puts src at dst. An existing dst is resolved with policy: folders merge, and
// files are skipped, renamed, or overwritten. top marks a task's own source items, the
// only level where "keep both" renames a folder instead of merging into it.
func (r *runner) place(kind TaskType, src, dst string, policy ConflictPolicy, top bool) error {
	if err := r.checkpoint(); err != nil {
		return err
	}
	dstInfo, err := os.Lstat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		return r.placeNew(kind, src, dst, top)
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", dst, err)
	}
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat %s: %w", src, err)
	}
	// The same item can also be reached through a link in either path.
	same := SamePath(src, dst) || os.SameFile(srcInfo, dstInfo)
	if srcInfo.IsDir() && dstInfo.IsDir() && !same && !(top && policy == ConflictRename) {
		if IsWithin(dst, src) {
			return fmt.Errorf("refusing to merge %s into %s: it contains the source", src, dst)
		}
		return r.mergeDir(kind, src, dst, policy)
	}
	c := Conflict{Src: src, Dst: dst, SrcSize: srcInfo.Size(), DstSize: dstInfo.Size(),
		SrcTime: srcInfo.ModTime(), DstTime: dstInfo.ModTime(), SrcDir: srcInfo.IsDir(), DstDir: dstInfo.IsDir()}
	p := policy
	if p == ConflictAsk {
		p = ConflictSkip
		if r.ctl.Ask != nil {
			ans, err := r.ctl.Ask(c)
			if err != nil {
				return err
			}
			if ans != "" && ans != ConflictAsk {
				p = ans
			}
		}
	}
	switch c.Resolve(p) {
	case ConflictSkip:
		r.addBytes(treeSize(r.ctl.Ctx, src))
		return nil
	case ConflictRename:
		return r.placeNew(kind, src, nextAvailableName(dst), top)
	case ConflictOverwrite:
		switch {
		case same:
			return fmt.Errorf("source and destination are the same: %s", src)
		case dstInfo.IsDir() && !srcInfo.IsDir():
			return fmt.Errorf("cannot overwrite the folder %s with a file", dst)
		case IsWithin(dst, src):
			return fmt.Errorf("refusing to overwrite %s: it contains the source %s", dst, src)
		}
		return r.replace(kind, src, dst)
	default:
		return fmt.Errorf("unknown conflict policy %q", p)
	}
}

// placeNew transfers src to the free path dst and reports it when it is a task's own item.
func (r *runner) placeNew(kind TaskType, src, dst string, top bool) error {
	var err error
	if kind == TaskMove {
		err = r.movePath(src, dst)
	} else {
		err = r.copyPath(src, dst)
	}
	if err == nil && top && r.ctl.Placed != nil {
		r.ctl.Placed(src, dst)
	}
	return err
}

// mergeDir merges the folder src into the existing folder dst, resolving each colliding
// item with policy. A move removes src afterwards unless something was left behind
// (skipped items stay in the source, as in other file managers).
func (r *runner) mergeDir(kind TaskType, src, dst string, policy ConflictPolicy) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read dir %s: %w", src, err)
	}
	for _, e := range entries {
		if err := r.place(kind, filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), policy, false); err != nil {
			return err
		}
	}
	if kind == TaskMove {
		if left, err := os.ReadDir(src); err == nil && len(left) == 0 {
			if err := os.Remove(src); err != nil {
				return fmt.Errorf("remove moved folder %s: %w", src, err)
			}
		}
	}
	return nil
}

// replace puts src over the existing dst. The new content is staged next to dst and
// swapped in only once it is complete, so a failed transfer never loses dst. A move
// deletes its source only after the swap succeeded.
func (r *runner) replace(kind TaskType, src, dst string) error {
	staged := tempSibling(dst, "bc-new")
	if kind == TaskMove {
		err := os.Rename(src, staged)
		if err == nil {
			r.addBytes(treeSize(r.ctl.Ctx, staged))
			err := swapIn(staged, dst)
			if r.leftover(err) {
				return nil
			}
			if err != nil {
				// staged *is* the source: put it back rather than delete it.
				if rerr := os.Rename(staged, src); rerr != nil {
					return fmt.Errorf("%w (the source is now at %s)", err, staged)
				}
				return err
			}
			return nil
		}
		if !IsCrossDevice(err) {
			return fmt.Errorf("move %s to %s: %w", src, dst, err)
		}
	}
	r.syncWrites = r.syncWrites || kind == TaskMove
	if err := r.copyPath(src, staged); err != nil {
		_ = os.RemoveAll(staged)
		return err
	}
	if err := swapIn(staged, dst); err != nil && !r.leftover(err) {
		_ = os.RemoveAll(staged) // a copy; the source is untouched
		return err
	}
	if kind == TaskMove {
		if err := os.RemoveAll(src); err != nil {
			return fmt.Errorf("copied but could not remove source %s: %w", src, err)
		}
	}
	return nil
}

// LeftoverError says that dst was replaced, but its previous version could not be removed
// (a program still has it open, for example) and remains at Path. The new item is in place.
type LeftoverError struct {
	Dst, Path string
	Err       error
}

func (e *LeftoverError) Error() string {
	return fmt.Sprintf("%s was replaced, but its old version could not be removed and is still at %s: %v", e.Dst, e.Path, e.Err)
}

func (e *LeftoverError) Unwrap() error { return e.Err }

// leftover reports whether err only means that an old version was left behind, and tells
// the user where.
func (r *runner) leftover(err error) bool {
	le, ok := errors.AsType[*LeftoverError](err)
	if ok {
		r.note(le.Error())
	}
	return ok
}

func (r *runner) note(text string) {
	if r.ctl.Note == nil {
		return
	}
	r.noteMu.Lock()
	defer r.noteMu.Unlock()
	r.ctl.Note(text)
}

// ReplaceWith replaces dst with the already-written staged item, restoring dst when the
// swap fails. staged is left in place on failure; the caller decides what happens to it.
// A *LeftoverError means the swap itself worked.
func ReplaceWith(staged, dst string) error { return swapIn(staged, dst) }

func swapIn(staged, dst string) error {
	backup := tempSibling(dst, "bc-old")
	if err := os.Rename(dst, backup); err != nil {
		return fmt.Errorf("prepare overwrite of %s: %w", dst, err)
	}
	if err := os.Rename(staged, dst); err != nil {
		_ = os.Rename(backup, dst)
		return fmt.Errorf("overwrite %s: %w", dst, err)
	}
	if err := os.RemoveAll(backup); err != nil {
		return &LeftoverError{Dst: dst, Path: backup, Err: err}
	}
	return nil
}

func tempSibling(path, tag string) string {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	for i := 0; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf(".%s.%s-%d-%d", base, tag, os.Getpid(), i))
		if !lexists(candidate) {
			return candidate
		}
	}
}

func (r *runner) movePath(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		r.addBytes(treeSize(r.ctl.Ctx, dst))
		return nil
	} else if !IsCrossDevice(err) {
		return fmt.Errorf("move %s to %s: %w", src, dst, err)
	}
	// Across drives a move is a copy, flushed to disk, then a delete of the source.
	r.syncWrites = true
	if err := r.copyPath(src, dst); err != nil {
		if !errors.Is(err, fs.ErrExist) { // someone else's item took the name meanwhile
			_ = os.RemoveAll(dst)
		}
		return err
	}
	syncDir(filepath.Dir(dst))
	if err := os.RemoveAll(src); err != nil {
		return fmt.Errorf("copied but could not remove source %s: %w", src, err)
	}
	return nil
}

func (r *runner) copyPath(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("stat %s: %w", src, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return r.copySymlink(src, dst)
	}
	if info.IsDir() {
		return r.copyDir(src, dst, info)
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeSocket|os.ModeDevice) != 0 {
		return fmt.Errorf("%s: %w", src, errSpecialFile) // opening it could wait forever
	}
	if info.Mode()&os.ModeIrregular != 0 && isDir(src) {
		return r.followLink(src, dst) // a Windows junction or mounted folder
	}
	if err := r.copyFile(src, dst, info); err != nil {
		return err
	}
	if r.ctl.Verify {
		if err := r.verifyCopy(src, dst); err != nil {
			_ = os.Remove(dst)
			return err
		}
	}
	return nil
}

func (r *runner) copySymlink(src, dst string) error {
	target, err := os.Readlink(src)
	if err == nil {
		if err := os.Symlink(target, dst); err == nil {
			return nil
		}
	}
	// Symlink creation can be unprivileged-forbidden (Windows); copy the referenced content instead.
	return r.followLink(src, dst)
}

// errSpecialFile is returned for pipes, sockets and devices, which have no content to copy.
var errSpecialFile = errors.New("a pipe, socket or device cannot be copied")

// followLink copies what the link src refers to. A link that leads back to a folder it is
// in (or to where the copy is going) would never end, so it is left out and reported.
func (r *runner) followLink(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("resolve link %s: %w", src, err)
	}
	if !info.IsDir() {
		return r.copyFile(src, dst, info)
	}
	target := RealPath(src)
	loop := IsWithin(target, RealPath(filepath.Dir(dst)))
	for p := filepath.Dir(src); !loop; p = filepath.Dir(p) {
		loop = IsWithin(target, RealPath(p))
		if filepath.Dir(p) == p {
			break
		}
	}
	if loop {
		r.note(fmt.Sprintf("link left out, it leads back to a folder it is in: %s", src))
		return nil
	}
	return r.copyDir(src, dst, info)
}

// RealPath resolves links (and Windows junctions) in p as far as p exists.
func RealPath(p string) string {
	if real, err := resolvePath(p); err == nil {
		return real
	}
	dir := filepath.Dir(p)
	if dir == p {
		return p
	}
	return filepath.Join(RealPath(dir), filepath.Base(p))
}

func isRealDir(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.IsDir()
}

// copyWorkers is how many files of one folder are copied at once. Small files are
// dominated by per-file overhead (open, create, close, metadata), which overlaps well on
// SSDs and network shares; large files are limited by the drive either way.
var copyWorkers = 4

// copyDir copies the folder src to the new folder dst: its files in parallel, then its
// subfolders, and finally the folder's own modification time (which copying changed).
func (r *runner) copyDir(src, dst string, info os.FileInfo) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(dst, dirPerm(info.Mode())); err != nil {
		return fmt.Errorf("mkdir %s: %w", dst, err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read dir %s: %w", src, err)
	}
	var files, dirs []os.DirEntry
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e)
		} else {
			files = append(files, e)
		}
	}
	if err := r.parallel(len(files), func(i int) error {
		err := r.copyPath(filepath.Join(src, files[i].Name()), filepath.Join(dst, files[i].Name()))
		if errors.Is(err, errSpecialFile) && !r.syncWrites { // a move would delete it
			r.note(err.Error())
			return nil
		}
		return err
	}); err != nil {
		return err
	}
	for _, d := range dirs {
		if err := r.checkpoint(); err != nil {
			return err
		}
		if err := r.copyPath(filepath.Join(src, d.Name()), filepath.Join(dst, d.Name())); err != nil {
			return err
		}
	}
	if r.syncWrites {
		syncDir(dst)
	}
	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	return nil
}

// parallel runs fn(0..n-1) on up to copyWorkers goroutines, checking for pause and cancel
// before each item, and returns the first error (after which no new item starts).
func (r *runner) parallel(n int, fn func(i int) error) error {
	workers := min(copyWorkers, n)
	if workers <= 1 || n < 4 {
		for i := range n {
			if err := r.checkpoint(); err != nil {
				return err
			}
			if err := fn(i); err != nil {
				return err
			}
		}
		return nil
	}
	var next atomic.Int64
	var stop atomic.Bool
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Go(func() {
			for !stop.Load() {
				i := int(next.Add(1) - 1)
				if i >= n {
					return
				}
				err := r.checkpoint()
				if err == nil {
					err = fn(i)
				}
				if err != nil {
					stop.Store(true)
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	return <-errs
}

func dirPerm(mode os.FileMode) os.FileMode {
	perm := mode.Perm()
	if perm == 0 {
		return 0o755
	}
	return perm | 0o700
}

// platformCopyEnabled can be turned off to compare against (or test) the portable copy.
var platformCopyEnabled = true

// copyChunk is how much of a file is copied between checkpoints (pause, cancel, progress).
const copyChunk = 4 << 20

// copyFile copies one file. The platform's own copy is tried first (CopyFile2 on Windows,
// which keeps alternate data streams such as the Mark-of-the-Web, attributes and times,
// and copies server-side on SMB; clonefile on macOS); otherwise io.CopyN lets the kernel
// use copy_file_range/sendfile (reflinks on Btrfs and XFS) chunk by chunk.
func (r *runner) copyFile(src, dst string, info os.FileInfo) (err error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if platformCopyEnabled {
		if handled, err := r.platformCopy(src, dst, info); handled {
			return err
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("close %s: %w", dst, cerr)
		}
		if err != nil {
			_ = os.Remove(dst)
			return
		}
		_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	}()
	for {
		if err := r.checkpoint(); err != nil {
			return err
		}
		n, cerr := io.CopyN(out, in, copyChunk)
		if n > 0 {
			r.addBytes(n)
		}
		if cerr == io.EOF {
			break
		}
		if cerr != nil {
			return fmt.Errorf("copy %s to %s: %w", src, dst, cerr)
		}
	}
	if r.syncWrites {
		if err := out.Sync(); err != nil {
			return fmt.Errorf("flush %s: %w", dst, err)
		}
	}
	return nil
}

func (r *runner) checkpoint() error {
	if r.ctl.Pause != nil {
		if err := r.ctl.Pause.Wait(r.ctl.Ctx); err != nil {
			return ErrCanceled
		}
	}
	if r.ctl.Ctx.Err() != nil {
		return ErrCanceled
	}
	return nil
}

func (r *runner) emit(force bool) {
	if r.ctl.Progress == nil {
		return
	}
	r.mu.Lock()
	now := time.Now()
	if !force && now.Sub(r.lastEmit) < 100*time.Millisecond {
		r.mu.Unlock()
		return
	}
	r.lastEmit = now
	p := r.progress
	r.mu.Unlock()
	r.ctl.Progress(p)
}

// treeSize sums the files below path, giving up when ctx ends.
func treeSize(ctx context.Context, path string) int64 {
	info, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// DeletePath removes a file or directory recursively.
func DeletePath(path string) error {
	if err := ValidateSource(path); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

// CreatePath creates a directory recursively or creates a file and its parent directories.
func CreatePath(path string, dir bool) error {
	if dir {
		return os.MkdirAll(path, 0o755)
	}
	parent := filepath.Dir(path)
	if parent != "." && parent != path {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

// CreateIn creates rel (a file, or a directory when dir is true) inside base. Parent folders
// are created as needed. The operation is confined to base with os.Root, so ".." components
// or symlinks can never place the new item outside the folder.
func CreateIn(base, rel string, dir bool) error {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	rel = filepath.Clean(rel)
	if dir {
		return root.MkdirAll(rel, 0o755)
	}
	if parent := filepath.Dir(rel); parent != "." {
		if err := root.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

// RenameIn renames oldName to newName inside base without replacing an existing item.
// Both names are resolved through os.Root, so the rename cannot escape base.
func RenameIn(base, oldName, newName string) error {
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(newName); err == nil && !SamePath(oldName, newName) {
		return fmt.Errorf("%w: %s", ErrExists, newName)
	}
	return root.Rename(oldName, newName)
}

// ErrExists is returned when a rename target already exists.
var ErrExists = errors.New("destination already exists")

// RenamePath renames a path without replacing an existing destination.
// A case-only rename of the same item is allowed on case-insensitive file systems.
func RenamePath(oldPath, newPath string) error {
	if lexists(newPath) && !SamePath(oldPath, newPath) {
		return fmt.Errorf("%w: %s", ErrExists, newPath)
	}
	return os.Rename(oldPath, newPath)
}

// ValidateSource rejects paths that must never be the subject of a file operation,
// such as file-system roots, drive roots, or empty/relative pseudo paths.
func ValidateSource(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("empty path")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("refusing to operate on non-absolute path %q", path)
	}
	clean := filepath.Clean(path)
	if filepath.Dir(clean) == clean {
		return fmt.Errorf("refusing to operate on root %s", clean)
	}
	return nil
}

// SamePath reports whether two paths refer to the same location, ignoring case on Windows/macOS.
func SamePath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if CaseInsensitiveFS() {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// IsWithin reports whether child equals parent or is nested below it.
func IsWithin(parent, child string) bool {
	p, c := filepath.Clean(parent), filepath.Clean(child)
	if CaseInsensitiveFS() {
		p, c = strings.ToLower(p), strings.ToLower(c)
	}
	if p == c {
		return true
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// CaseInsensitiveFS reports whether names that differ only in case usually mean the same item.
func CaseInsensitiveFS() bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}

// errNotSameDevice is ERROR_NOT_SAME_DEVICE returned by MoveFileEx on Windows.
const errNotSameDevice = syscall.Errno(17)

// IsCrossDevice reports whether a rename failed because source and target are on different
// drives.
func IsCrossDevice(err error) bool {
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		if runtime.GOOS == "windows" {
			if errno == errNotSameDevice {
				return true
			}
		} else if errno == syscall.EXDEV {
			return true
		}
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "cross-device") || strings.Contains(s, "different disk drive")
}

func lexists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func nextAvailableName(path string) string {
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" || isDir(path) {
		// Dotfiles (".bashrc") and directories keep their full name as the stem.
		stem, ext = base, ""
	}
	for i := 1; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if !lexists(candidate) {
			return candidate
		}
	}
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
