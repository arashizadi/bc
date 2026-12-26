//go:build windows

package fs

import (
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
)

// changeSource tells when folders change. bc does this itself on Windows: fsnotify (1.10.1)
// can close a handle twice there (fsnotify issue 768). By then the number may belong to a
// file bc has open, or to the Go runtime, which then crashes or waits for ever.
//
// Every folder has a goroutine that owns its handles and is the only one to close them.
type changeSource struct {
	changed func(dir string)
	gone    func(dir string)

	mu     sync.Mutex
	dirs   map[string]*dirWatch
	closed bool
}

type dirWatch struct {
	dir    string
	id     os.FileInfo    // which folder had this path when the watch began
	change windows.Handle // signaled when something in the folder changes
	stop   windows.Handle // event that ends the goroutine; set only under changeSource.mu
	done   chan struct{}
}

// newChangeSource returns a source that calls changed when something in a watched folder
// was added, removed, renamed or written to, and gone when the folder itself is no longer
// at its path. lost is never called: Windows signals that there are changes, not which.
func newChangeSource(changed, gone func(dir string), _ func()) (*changeSource, error) {
	return &changeSource{changed: changed, gone: gone, dirs: map[string]*dirWatch{}}, nil
}

const watchedChanges = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
	windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_LAST_WRITE

func (s *changeSource) Add(dir string) error {
	s.mu.Lock()
	known := s.dirs[dir]
	s.mu.Unlock()
	if known != nil {
		if known.inPlace() {
			return nil
		}
		_ = s.Remove(dir) // another folder has taken its place
	}
	// Not under the lock: these can take long on a slow drive.
	id, err := folderID(dir)
	if err != nil {
		return err
	}
	change, err := windows.FindFirstChangeNotification(dir, false, watchedChanges)
	if err != nil {
		return &os.PathError{Op: "watch", Path: dir, Err: err}
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.FindCloseChangeNotification(change)
		return os.NewSyscallError("CreateEvent", err)
	}
	d := &dirWatch{dir: dir, id: id, change: change, stop: stop, done: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.dirs[dir] != nil {
		_ = windows.FindCloseChangeNotification(change)
		_ = windows.CloseHandle(stop)
		if s.closed {
			return os.ErrClosed
		}
		return nil
	}
	s.dirs[dir] = d
	go s.run(d)
	return nil
}

func (s *changeSource) run(d *dirWatch) {
	gone := s.follow(d)

	s.mu.Lock()
	if s.dirs[d.dir] == d {
		delete(s.dirs, d.dir)
	}
	// Nobody can reach d.stop from here on.
	_ = windows.FindCloseChangeNotification(d.change)
	_ = windows.CloseHandle(d.stop)
	s.mu.Unlock()
	close(d.done)

	if gone { // last, so that the folder can be created and added again right away
		s.gone(d.dir)
	}
}

// follow reports the changes in d until it is stopped, or until the folder is gone.
func (s *changeSource) follow(d *dirWatch) (gone bool) {
	for {
		// The first of several signaled handles is returned, so stop always wins.
		ev, err := windows.WaitForMultipleObjects([]windows.Handle{d.stop, d.change}, false, windows.INFINITE)
		if err == nil && ev == windows.WAIT_OBJECT_0 {
			return false
		}
		if err == nil {
			// Ask for the next change before reporting this one, or one could be missed.
			err = windows.FindNextChangeNotification(d.change)
		}
		if err != nil || !d.inPlace() {
			return true
		}
		s.changed(d.dir)
		// A folder is not told that it was renamed itself, but its parent is.
		for _, sub := range s.watchedIn(d.dir) {
			if !sub.inPlace() {
				s.gone(sub.dir)
			}
		}
	}
}

// watchedIn returns the watched folders directly inside dir.
func (s *changeSource) watchedIn(dir string) []*dirWatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*dirWatch
	for p, d := range s.dirs {
		if p != dir && filepath.Dir(p) == dir {
			out = append(out, d)
		}
	}
	return out
}

// inPlace reports whether the watched folder is still the one at its path.
func (d *dirWatch) inPlace() bool {
	now, err := folderID(d.dir)
	return err == nil && os.SameFile(d.id, now)
}

func folderID(dir string) (os.FileInfo, error) {
	fi, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	// Go reads the ID when it is first compared, by path. That must be now, while the path
	// still leads to this folder.
	os.SameFile(fi, fi)
	return fi, nil
}

// Remove stops watching dir and returns when its handles are closed.
func (s *changeSource) Remove(dir string) error {
	s.mu.Lock()
	d := s.dirs[dir]
	if d != nil {
		delete(s.dirs, dir)
		_ = windows.SetEvent(d.stop)
	}
	s.mu.Unlock()
	if d != nil {
		<-d.done
	}
	return nil
}

func (s *changeSource) Close() error {
	s.mu.Lock()
	s.closed = true
	var all []*dirWatch
	for dir, d := range s.dirs {
		all = append(all, d)
		delete(s.dirs, dir)
		_ = windows.SetEvent(d.stop)
	}
	s.mu.Unlock()
	for _, d := range all {
		<-d.done
	}
	return nil
}
