package fs

import (
	"path/filepath"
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
	want    map[string]bool
	watched map[string]bool
	timers  map[string]*time.Timer
	first   map[string]time.Time // when the oldest change not reported yet happened
	closed  bool
}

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
	want := map[string]bool{}
	for _, d := range dirs {
		if d != "" && filepath.IsAbs(d) {
			want[filepath.Clean(d)] = true
		}
	}
	w.mu.Lock()
	w.want = want
	w.mu.Unlock()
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
	var add, remove []string
	for d := range w.watched {
		if !w.want[d] {
			remove = append(remove, d)
			delete(w.watched, d)
		}
	}
	for d := range w.want {
		if !w.watched[d] {
			add = append(add, d)
		}
	}
	w.mu.Unlock()
	for _, d := range remove {
		_ = w.w.Remove(d)
	}
	for _, d := range add {
		start := time.Now()
		if w.w.Add(d) != nil {
			continue
		}
		w.mu.Lock()
		w.watched[d] = true
		if time.Since(start) > w.debounce {
			w.schedule(d) // it may have changed since it was listed
		}
		w.mu.Unlock()
	}
}

// Close stops the watcher and its goroutine.
func (w *Watcher) Close() error {
	w.mu.Lock()
	w.closed = true
	for _, t := range w.timers {
		t.Stop()
	}
	w.mu.Unlock()
	return w.w.Close()
}
