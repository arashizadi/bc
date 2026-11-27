package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	Ask func(src, dst string) (ConflictPolicy, error)
}

type runner struct {
	ctl      Control
	progress Progress
	lastEmit time.Time
}

// ExecuteTask executes a queued copy or move task with conflict policy handling.
func ExecuteTask(task Task) error {
	return ExecuteTaskWithControl(task, Control{})
}

// ExecuteTaskWithControl executes a task honoring cancellation, pause, progress, and ask hooks.
func ExecuteTaskWithControl(task Task, ctl Control) error {
	if ctl.Ctx == nil {
		ctl.Ctx = context.Background()
	}
	r := &runner{ctl: ctl}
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
		r.progress.TotalItems++
		r.progress.TotalBytes += treeSize(src)
	}
	for _, src := range task.Sources {
		if err := r.checkpoint(); err != nil {
			return err
		}
		dst := filepath.Join(task.Target, filepath.Base(src))
		itemPolicy := policy
		if SamePath(src, dst) {
			// Copying into the same folder with "keep both" makes a numbered duplicate.
			if task.Type != TaskCopy || itemPolicy != ConflictRename {
				return fmt.Errorf("source and destination are the same: %s", src)
			}
		} else if IsWithin(src, task.Target) {
			return fmt.Errorf("cannot %s %s into itself", task.Type, src)
		}
		if itemPolicy == ConflictAsk && exists(dst) {
			itemPolicy = ConflictSkip
			if ctl.Ask != nil {
				p, err := ctl.Ask(src, dst)
				if err != nil {
					return err
				}
				if p != "" && p != ConflictAsk {
					itemPolicy = p
				}
			}
		}
		if itemPolicy == ConflictOverwrite && exists(dst) && IsWithin(dst, src) {
			return fmt.Errorf("refusing to overwrite %s: it contains the source %s", dst, src)
		}
		resolvedDst, skip, err := resolveConflict(dst, itemPolicy)
		if err != nil {
			return err
		}
		if skip {
			r.progress.DoneItems++
			r.progress.DoneBytes += treeSize(src)
			r.emit(true)
			continue
		}
		r.progress.Current = src
		r.emit(true)
		if err := r.transfer(task.Type, src, resolvedDst); err != nil {
			return err
		}
		r.progress.DoneItems++
		r.emit(true)
	}
	return nil
}

// transfer places src at dst. When dst already exists (overwrite), the new content is
// staged next to it and swapped in only after it has been fully written.
func (r *runner) transfer(kind TaskType, src, dst string) error {
	if !lexists(dst) {
		if kind == TaskMove {
			return r.movePath(src, dst)
		}
		return r.copyPath(src, dst)
	}
	staged := tempSibling(dst, "bc-new")
	var err error
	if kind == TaskMove {
		err = r.movePath(src, staged)
	} else {
		err = r.copyPath(src, staged)
	}
	if err != nil {
		_ = os.RemoveAll(staged)
		return err
	}
	return replacePath(staged, dst)
}

// replacePath atomically-as-possible swaps staged into dst, restoring dst on failure.
func replacePath(staged, dst string) error {
	backup := tempSibling(dst, "bc-old")
	if err := os.Rename(dst, backup); err != nil {
		_ = os.RemoveAll(staged)
		return fmt.Errorf("prepare overwrite of %s: %w", dst, err)
	}
	if err := os.Rename(staged, dst); err != nil {
		_ = os.Rename(backup, dst)
		_ = os.RemoveAll(staged)
		return fmt.Errorf("overwrite %s: %w", dst, err)
	}
	if err := os.RemoveAll(backup); err != nil {
		return fmt.Errorf("remove previous %s: %w", dst, err)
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
		r.progress.DoneBytes += treeSize(dst)
		return nil
	} else if !isCrossDevice(err) {
		return fmt.Errorf("move %s to %s: %w", src, dst, err)
	}
	if err := r.copyPath(src, dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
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
		return r.copyDir(src, dst, info.Mode())
	}
	return r.copyFile(src, dst, info)
}

func (r *runner) copySymlink(src, dst string) error {
	target, err := os.Readlink(src)
	if err == nil {
		if err := os.Symlink(target, dst); err == nil {
			return nil
		}
	}
	// Symlink creation can be unprivileged-forbidden (Windows); copy the referenced content instead.
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("resolve link %s: %w", src, err)
	}
	if info.IsDir() {
		return r.copyDir(src, dst, info.Mode())
	}
	return r.copyFile(src, dst, info)
}

func (r *runner) copyDir(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(dst, dirPerm(mode)); err != nil {
		return fmt.Errorf("mkdir %s: %w", dst, err)
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read dir %s: %w", src, err)
	}
	for _, e := range entries {
		if err := r.checkpoint(); err != nil {
			return err
		}
		if err := r.copyPath(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func dirPerm(mode os.FileMode) os.FileMode {
	perm := mode.Perm()
	if perm == 0 {
		return 0o755
	}
	return perm | 0o700
}

func (r *runner) copyFile(src, dst string, info os.FileInfo) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	defer func() {
		if cerr := out.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("close %s: %w", dst, cerr)
		}
		if err != nil {
			_ = os.Remove(dst)
		}
	}()

	buf := make([]byte, 1<<20)
	for {
		if err := r.checkpoint(); err != nil {
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return fmt.Errorf("copy %s to %s: %w", src, dst, werr)
			}
			r.progress.DoneBytes += int64(n)
			r.emit(false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf("copy %s to %s: %w", src, dst, rerr)
		}
	}
	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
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
	now := time.Now()
	if !force && now.Sub(r.lastEmit) < 100*time.Millisecond {
		return
	}
	r.lastEmit = now
	r.ctl.Progress(r.progress)
}

func treeSize(path string) int64 {
	info, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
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
	if caseInsensitiveFS() {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

// IsWithin reports whether child equals parent or is nested below it.
func IsWithin(parent, child string) bool {
	p, c := filepath.Clean(parent), filepath.Clean(child)
	if caseInsensitiveFS() {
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

func caseInsensitiveFS() bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}

// errNotSameDevice is ERROR_NOT_SAME_DEVICE returned by MoveFileEx on Windows.
const errNotSameDevice = syscall.Errno(17)

func isCrossDevice(err error) bool {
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

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func lexists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func resolveConflict(dst string, policy ConflictPolicy) (resolved string, skip bool, err error) {
	if !lexists(dst) {
		return dst, false, nil
	}
	switch policy {
	case ConflictSkip, ConflictAsk:
		return "", true, nil
	case ConflictOverwrite:
		// The existing destination is replaced only after the new content is staged.
		return dst, false, nil
	case ConflictRename:
		return nextAvailableName(dst), false, nil
	default:
		return "", false, fmt.Errorf("unknown conflict policy %q", policy)
	}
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
