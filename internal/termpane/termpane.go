// Package termpane runs an interactive shell on a pseudo-terminal (ConPTY on Windows, a
// Unix PTY elsewhere) and emulates its screen so bc can draw it inside a pane (RFC K4).
package termpane

import (
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"
	"github.com/charmbracelet/x/xpty"
)

// Terminal is a running shell with an emulated screen. It is safe for concurrent use:
// PTY output is applied on a background goroutine while the UI renders and sends keys.
type Terminal struct {
	mu     sync.Mutex
	emu    *vt.Emulator
	pty    xpty.Pty
	cmd    *exec.Cmd
	cancel context.CancelFunc

	// Updates receives a value (coalesced) whenever the screen changes.
	Updates chan struct{}
	// Exited is closed when the shell exits; Err reports why.
	Exited chan struct{}
	err    error
	input  inputQueue
}

// inputQueue holds what is on its way to the shell. A shell that runs a command does not
// read its input, and the system buffers only a little: writing directly would block the
// whole program on a long paste, and block for good when the command waits for its output
// to be read.
type inputQueue struct {
	mu     sync.Mutex
	buf    []byte
	closed bool
	ready  chan struct{}
}

func (q *inputQueue) Write(b []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return 0, io.ErrClosedPipe
	}
	q.buf = append(q.buf, b...)
	q.wake()
	return len(b), nil
}

func (q *inputQueue) wake() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *inputQueue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.wake()
}

// copyTo writes the queue to w until it is closed or w fails.
func (q *inputQueue) copyTo(w io.Writer) {
	for range q.ready {
		q.mu.Lock()
		b, closed := q.buf, q.closed
		q.buf = nil
		q.mu.Unlock()
		if len(b) > 0 {
			if _, err := w.Write(b); err != nil {
				q.Close() // the shell is gone: collect nothing more for it
				return
			}
		}
		if closed {
			return
		}
	}
}

// DefaultShell picks the user's shell: $SHELL on Unix; pwsh, then powershell, then
// %COMSPEC% on Windows.
func DefaultShell() []string {
	if runtime.GOOS == "windows" {
		for _, s := range []string{"pwsh.exe", "powershell.exe"} {
			if p, err := exec.LookPath(s); err == nil {
				return []string{p, "-NoLogo"}
			}
		}
		if c := os.Getenv("COMSPEC"); c != "" {
			return []string{c}
		}
		return []string{"cmd.exe"}
	}
	if s := os.Getenv("SHELL"); s != "" {
		return []string{s}
	}
	return []string{"/bin/sh"}
}

// Start launches argv in dir on a w×h terminal.
func Start(argv []string, dir string, w, h int) (*Terminal, error) {
	w, h = max(w, 10), max(h, 3)
	p, err := xpty.NewPty(w, h)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "BC_TERMINAL=1")
	if err := p.Start(cmd); err != nil {
		p.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &Terminal{
		emu: vt.NewEmulator(w, h), pty: p, cmd: cmd, cancel: cancel,
		Updates: make(chan struct{}, 1), Exited: make(chan struct{}),
		input: inputQueue{ready: make(chan struct{}, 1)},
	}
	go t.pumpOutput()
	go t.input.copyTo(p)
	go func() { _, _ = io.Copy(&t.input, t.emu) }() // keys, pastes and terminal replies (e.g. cursor reports)
	go func() {
		t.err = xpty.WaitProcess(ctx, cmd)
		close(t.Exited)
		t.notify()
	}()
	return t, nil
}

func (t *Terminal) pumpOutput() {
	buf := make([]byte, 32<<10)
	for {
		n, err := t.pty.Read(buf)
		if n > 0 {
			t.mu.Lock()
			_, _ = t.emu.Write(buf[:n])
			t.mu.Unlock()
			t.notify()
		}
		if err != nil {
			return
		}
	}
}

func (t *Terminal) notify() {
	select {
	case t.Updates <- struct{}{}:
	default: // an update is already pending; the next render picks up everything
	}
}

// Render returns the current screen with styling.
func (t *Terminal) Render() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Render()
}

// Cursor returns the cursor cell.
func (t *Terminal) Cursor() (x, y int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	pos := t.emu.CursorPosition()
	return pos.X, pos.Y
}

// Resize changes the terminal size.
func (t *Terminal) Resize(w, h int) {
	w, h = max(w, 10), max(h, 3)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.emu.Width() == w && t.emu.Height() == h {
		return
	}
	t.emu.Resize(w, h)
	_ = t.pty.Resize(w, h)
}

// SendKey forwards a key press to the shell, encoded for the current terminal modes.
func (t *Terminal) SendKey(k uv.Key) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if seq := modifiedKeySeq(k); seq != "" {
		_, _ = t.input.Write([]byte(seq))
		return
	}
	t.emu.SendKey(uv.KeyPressEvent(k))
}

// Paste sends text, bracketed when the application enabled bracketed paste.
func (t *Terminal) Paste(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.emu.Paste(s)
}

// Err reports how the shell exited (valid after Exited is closed).
func (t *Terminal) Err() error { return t.err }

// Close terminates the shell and releases the PTY.
func (t *Terminal) Close() {
	t.cancel()
	select {
	case <-t.Exited:
	case <-time.After(2 * time.Second):
	}
	t.input.Close()
	_ = t.pty.Close()
	t.mu.Lock()
	_ = t.emu.Close()
	t.mu.Unlock()
}
