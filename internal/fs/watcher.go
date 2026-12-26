package fs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watcher reports folders whose contents changed (RFC B9). Bursts of events for the same
// folder are coalesced over Debounce so a large copy or extraction triggers one refresh.
type Watcher struct {
	Changes <-chan string

	w        *fsnotify.Watcher
	out      chan string
	debounce time.Duration

	applyMu sync.Mutex // held while the set of watched folders changes; taken before mu
	mu      sync.Mutex
	want    map[string]time.Time // wanted folders, and since when
	watched map[string]bool
	timers  map[string]*time.Timer
	first   map[string]time.Time // when the oldest change not reported yet happened
	polled  map[string]time.Time // watched by looking at their time stamp, and the last one
	polling bool
	closed  bool

	limit     int // most entries of a folder the system watches; 0 means any number
	pollEvery time.Duration
}

// openFilesLimit is the limit on systems that watch a folder by opening every file in it
// (kqueue): a huge folder would use up the files bc may open, and nothing would work.
const openFilesLimit = 1000

// maxWait is how long steady changes (a log file being written) can hold back a report.
const maxWait = 2 * time.Second

// NewWatcher starts a watcher; call Close when done.
func NewWatcher(debounce time.Duration) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	out := make(chan string, 16)
	w := &Watcher{
		Changes:  out,
		w:        fw,
		out:      out,
		debounce: debounce,
		watched:  map[string]bool{},
		timers:   map[string]*time.Timer{},
		first:    map[string]time.Time{},
		polled:   map[string]time.Time{},

		pollEvery: 2 * time.Second,
	}
	switch runtime.GOOS {
	case "linux", "windows":
	default:
		w.limit = openFilesLimit
	}
	go w.loop()
	return w, nil
}

func (w *Watcher) loop() {
	for {
		select {
		case ev, ok := <-w.w.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod {
				continue // metadata-only changes do not alter a listing
			}
			w.mu.Lock()
			w.schedule(filepath.Dir(ev.Name))
			gone := (ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename)) && w.watched[ev.Name]
			if gone {
				// The watched folder itself is gone. Forget it, so that Watch adds it again
				// when it is back.
				w.schedule(ev.Name)
				delete(w.watched, ev.Name)
			}
			w.mu.Unlock()
			if gone {
				// Not under the lock: fsnotify may wait for this loop to take an event.
				go w.forget(ev.Name)
			}
		case _, ok := <-w.w.Errors:
			if !ok {
				return
			}
			// Events were lost (too many at once): every folder may have changed.
			w.mu.Lock()
			for d := range w.watched {
				w.schedule(d)
			}
			w.mu.Unlock()
		}
	}
}

// forget drops fsnotify's watch of a folder that is gone, unless it is watched again already.
func (w *Watcher) forget(dir string) {
	w.applyMu.Lock()
	defer w.applyMu.Unlock()
	w.mu.Lock()
	again := w.watched[dir] || w.closed
	w.mu.Unlock()
	if !again {
		_ = w.w.Remove(dir)
	}
}

// schedule reports dir soon; w.mu is held.
func (w *Watcher) schedule(dir string) {
	if w.closed || !w.watched[dir] {
		return
	}
	if t, ok := w.timers[dir]; ok {
		if time.Since(w.first[dir]) < maxWait {
			t.Reset(w.debounce)
		}
		return
	}
	w.first[dir] = time.Now()
	w.timers[dir] = time.AfterFunc(w.debounce, func() { w.report(dir) })
}

func (w *Watcher) report(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.timers, dir)
	delete(w.first, dir)
	if w.closed {
		return
	}
	if _, polled := w.polled[dir]; w.limit > 0 && !polled && w.watched[dir] {
		go w.demote(dir) // it may have grown too large
	}
	select {
	case w.out <- dir:
	default: // the UI is behind; try again later rather than lose the change
		w.first[dir] = time.Now()
		w.timers[dir] = time.AfterFunc(w.debounce, func() { w.report(dir) })
	}
}

// Watch replaces the watched set with dirs (non-local or missing paths are ignored).
func (w *Watcher) Watch(dirs ...string) {
	w.setWanted(dirs)
	w.apply()
}

// WatchLater is Watch without waiting: starting to watch a folder on a slow drive can take
// seconds.
func (w *Watcher) WatchLater(dirs ...string) {
	w.setWanted(dirs)
	go w.apply()
}

func (w *Watcher) setWanted(dirs []string) {
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	want := map[string]time.Time{}
	for _, d := range dirs {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		d = filepath.Clean(d)
		want[d] = now
		if since, ok := w.want[d]; ok {
			want[d] = since
		}
	}
	w.want = want
}

// apply makes the watched folders match the wanted ones. w.mu is never held while calling
// fsnotify: its Add and Remove wait for its reader, which may be waiting for loop to take
// an event, and loop needs w.mu.
func (w *Watcher) apply() {
	w.applyMu.Lock()
	defer w.applyMu.Unlock()
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	var remove []string
	add := map[string]time.Time{}
	for d := range w.watched {
		if _, ok := w.want[d]; !ok {
			if _, polled := w.polled[d]; !polled {
				remove = append(remove, d)
			}
			delete(w.watched, d)
			delete(w.polled, d)
		}
	}
	for d, since := range w.want {
		if !w.watched[d] {
			add[d] = since
		}
	}
	w.mu.Unlock()
	for _, d := range remove {
		_ = w.w.Remove(d)
	}
	for d, since := range add {
		large := w.tooLarge(d)
		if !large {
			err := w.w.Add(d)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			// Otherwise the system has no watches or files left, or cannot watch this drive.
			large = err != nil
		}
		if large && !w.poll(d) {
			continue
		}
		missed := changedSince(d, since)
		w.mu.Lock()
		w.watched[d] = true
		if missed {
			w.schedule(d)
		}
		w.mu.Unlock()
	}
}

// tooLarge reports whether dir has more entries than the system can watch.
func (w *Watcher) tooLarge(dir string) bool {
	if w.limit <= 0 {
		return false
	}
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(w.limit + 1)
	return len(names) > w.limit
}

// demote switches a watched folder that has grown too large to polling.
func (w *Watcher) demote(dir string) {
	if !w.tooLarge(dir) {
		return
	}
	w.applyMu.Lock()
	defer w.applyMu.Unlock()
	w.mu.Lock()
	_, polled := w.polled[dir]
	skip := polled || !w.watched[dir] || w.closed
	w.mu.Unlock()
	if !skip && w.poll(dir) {
		_ = w.w.Remove(dir)
	}
}

// poll watches dir by its time stamp, which changes when an entry is added, removed or
// renamed (but not when a file in it is written to). It fails when dir is not readable.
func (w *Watcher) poll(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.polled[dir] = info.ModTime()
	if !w.polling && !w.closed {
		w.polling = true
		go w.pollLoop()
	}
	return true
}

// pollLoop runs while there are folders to poll.
func (w *Watcher) pollLoop() {
	for {
		time.Sleep(w.pollEvery)
		w.mu.Lock()
		if w.closed || len(w.polled) == 0 {
			w.polling = false
			w.mu.Unlock()
			return
		}
		last := map[string]time.Time{}
		for d, t := range w.polled {
			last[d] = t
		}
		w.mu.Unlock()
		for d, t := range last {
			info, err := os.Stat(d) // may take long on a slow drive, so not under the lock
			w.mu.Lock()
			now, still := w.polled[d]
			switch {
			case !still || !now.Equal(t):
			case err != nil:
				// The folder is gone. Forget it, so that Watch adds it again when it is back.
				w.schedule(d)
				delete(w.polled, d)
				delete(w.watched, d)
			case !info.ModTime().Equal(t):
				w.polled[d] = info.ModTime()
				w.schedule(d)
			}
			w.mu.Unlock()
		}
	}
}

// changedSince reports whether something may have been added to or removed from dir after
// t: between the moment a folder is listed and the moment it is watched, nobody would
// report that. File systems store times coarsely, so a close call counts as a change.
func changedSince(dir string, t time.Time) bool {
	info, err := os.Stat(dir)
	return err != nil || info.ModTime().After(t.Add(-2*time.Second))
}

// Close stops the watcher and its goroutine.
func (w *Watcher) Close() error {
	w.mu.Lock()
	w.closed = true
	for _, t := range w.timers {
		t.Stop()
	}
	w.mu.Unlock()
	// fsnotify (1.10.1, Windows) loses the request to close when events overflow at the same
	// moment, and then waits for ever. bc must still exit, so it stops waiting.
	done := make(chan error, 1)
	go func() { done <- w.w.Close() }()
	select {
	case err := <-done:
		return err
	case <-time.After(closeWait):
		return nil
	}
}

// closeWait is how long Close waits for fsnotify.
const closeWait = time.Second
