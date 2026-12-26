//go:build !windows

package fs

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

// changeSource tells when folders change.
type changeSource struct{ w *fsnotify.Watcher }

// newChangeSource returns a source that calls changed when something in a watched folder
// was added, removed, renamed or written to, gone when a folder is no longer at its path
// (watched or not), and lost when there were too many changes to report them all.
func newChangeSource(changed, gone func(dir string), lost func()) (*changeSource, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			select {
			case ev, ok := <-w.Events:
				if !ok {
					return
				}
				if ev.Op == fsnotify.Chmod {
					continue // metadata-only changes do not alter a listing
				}
				changed(filepath.Dir(ev.Name))
				if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
					gone(ev.Name)
				}
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
				lost()
			}
		}
	}()
	return &changeSource{w: w}, nil
}

func (s *changeSource) Add(dir string) error    { return s.w.Add(dir) }
func (s *changeSource) Remove(dir string) error { return s.w.Remove(dir) }
func (s *changeSource) Close() error            { return s.w.Close() }
