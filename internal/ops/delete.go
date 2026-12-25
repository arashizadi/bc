package ops

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Delete task types. They run through the same background job machinery as copies (with
// progress, pause and cancel) but are never placed in the paste queue.
const (
	TaskDelete TaskType = "delete" // permanent
	TaskTrash  TaskType = "trash"
	// Archive jobs: extract one archive into Target, or zip Sources into the file Target.
	TaskExtract TaskType = "extract"
	TaskZip     TaskType = "zip"
	// Single steps of a reviewed plan: rename Sources[0] to the path Target, or create the
	// folder Target.
	TaskRename TaskType = "rename"
	TaskMkdir  TaskType = "mkdir"
)

// IsDelete reports whether t removes its sources rather than copying them.
func (t TaskType) IsDelete() bool { return t == TaskDelete || t == TaskTrash }

// DeleteWithControl permanently deletes each source, one file at a time, so a large tree
// reports progress and can be paused or canceled part-way. Symlinks, junctions and other
// reparse points are removed as links: their targets are never entered.
func DeleteWithControl(sources []string, ctl Control) error {
	r := newRunner(ctl)
	for _, src := range sources {
		if err := ValidateSource(src); err != nil {
			return err
		}
		size := treeSize(r.ctl.Ctx, src)
		r.with(func(p *Progress) { p.TotalItems++; p.TotalBytes += size })
	}
	for _, src := range sources {
		r.with(func(p *Progress) { p.Current = src })
		r.emit(true)
		if err := r.deleteTree(src); err != nil {
			return err
		}
		r.with(func(p *Progress) { p.DoneItems++ })
		r.emit(true)
		if ctl.Done != nil {
			ctl.Done(src)
		}
	}
	return nil
}

func (r *runner) deleteTree(p string) error {
	if err := r.checkpoint(); err != nil {
		return err
	}
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat %s: %w", p, err)
	}
	if info.IsDir() && info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
		entries, err := os.ReadDir(p)
		if err != nil {
			return fmt.Errorf("read dir %s: %w", p, err)
		}
		for _, e := range entries {
			if err := r.deleteTree(filepath.Join(p, e.Name())); err != nil {
				return err
			}
		}
	}
	// A link or junction is removed itself (Windows removes a junction with
	// RemoveDirectory, leaving its target alone); os.Remove also clears read-only.
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete %s: %w", p, err)
	}
	if !info.IsDir() {
		r.addBytes(info.Size())
	}
	return nil
}
