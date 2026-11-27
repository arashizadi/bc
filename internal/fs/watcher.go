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

	mu      sync.Mutex
	watched map[string]bool
	timers  map[string]*time.Timer
	closed  bool
}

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
			w.schedule(filepath.Dir(ev.Name))
		case _, ok := <-w.w.Errors:
			if !ok {
				return
			}
		}
	}
}

func (w *Watcher) schedule(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || !w.watched[dir] {
		return
	}
	if t, ok := w.timers[dir]; ok {
		t.Reset(w.debounce)
		return
	}
	w.timers[dir] = time.AfterFunc(w.debounce, func() {
		w.mu.Lock()
		delete(w.timers, dir)
		closed := w.closed
		w.mu.Unlock()
		if closed {
			return
		}
		select {
		case w.out <- dir:
		default: // the UI already has pending refreshes queued
		}
	})
}

// Watch replaces the watched set with dirs (non-local or missing paths are ignored).
func (w *Watcher) Watch(dirs ...string) {
	want := map[string]bool{}
	for _, d := range dirs {
		if d != "" && filepath.IsAbs(d) {
			want[filepath.Clean(d)] = true
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for d := range w.watched {
		if !want[d] {
			_ = w.w.Remove(d)
			delete(w.watched, d)
		}
	}
	for d := range want {
		if !w.watched[d] && w.w.Add(d) == nil {
			w.watched[d] = true
		}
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
