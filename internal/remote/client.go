package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Entry is a remote directory entry.
type Entry struct {
	Name    string
	Path    string
	IsDir   bool
	IsLink  bool
	Size    int64
	ModTime time.Time
	Mode    os.FileMode
}

// Client is one authenticated SSH connection with an SFTP session.
type Client struct {
	ssh       *ssh.Client
	sftp      *sftp.Client
	home      string
	done      chan struct{}
	closeOnce sync.Once
}

// Pool caches one Client per profile key and reconnects transparently when one dies.
type Pool struct {
	mu      sync.Mutex
	clients map[string]*Client
	dialing map[string]*sync.Mutex
}

// NewPool returns an empty connection pool.
func NewPool() *Pool {
	return &Pool{clients: map[string]*Client{}, dialing: map[string]*sync.Mutex{}}
}

// Get returns a live client for p, dialing (and prompting through ask) when needed.
func (pl *Pool) Get(ctx context.Context, key string, p Profile, ask Prompter) (*Client, error) {
	pl.mu.Lock()
	if c, ok := pl.clients[key]; ok && c.alive() {
		pl.mu.Unlock()
		return c, nil
	}
	lock, ok := pl.dialing[key]
	if !ok {
		lock = &sync.Mutex{}
		pl.dialing[key] = lock
	}
	pl.mu.Unlock()

	// One dial per profile at a time, so concurrent callers share a single prompt sequence.
	lock.Lock()
	defer lock.Unlock()
	pl.mu.Lock()
	if c, ok := pl.clients[key]; ok && c.alive() {
		pl.mu.Unlock()
		return c, nil
	}
	pl.mu.Unlock()

	c, err := Dial(ctx, p, ask)
	if err != nil {
		return nil, err
	}
	pl.mu.Lock()
	pl.clients[key] = c
	pl.mu.Unlock()
	return c, nil
}

// Existing returns the live client for key without dialing.
func (pl *Pool) Existing(key string) (*Client, bool) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	c, ok := pl.clients[key]
	if ok && !c.alive() {
		return nil, false
	}
	return c, ok
}

// Drop closes and forgets the client for key.
func (pl *Pool) Drop(key string) {
	pl.mu.Lock()
	c := pl.clients[key]
	delete(pl.clients, key)
	pl.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

// Close closes every pooled connection.
func (pl *Pool) Close() {
	pl.mu.Lock()
	clients := pl.clients
	pl.clients = map[string]*Client{}
	pl.mu.Unlock()
	for _, c := range clients {
		c.Close()
	}
}

// Dial connects and authenticates to p. Host keys are verified against known_hosts.
func Dial(ctx context.Context, p Profile, ask Prompter) (*Client, error) {
	if p.Host == "" {
		return nil, errors.New("missing host")
	}
	user := p.User
	if user == "" {
		user = currentUser()
	}
	port := p.Port
	if port <= 0 {
		port = 22
	}
	addr := net.JoinHostPort(p.Host, strconv.Itoa(port))
	methods, cleanup := authMethods(ctx, Profile{Host: p.Host, User: user, KeyPath: p.KeyPath}, ask)
	defer cleanup()
	cfg := &ssh.ClientConfig{
		User:            user,
		Auth:            methods,
		HostKeyCallback: hostKeyCallback(ctx, ask),
		Timeout:         10 * time.Second,
	}
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	// The handshake may wait on user prompts; the context bounds it.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	stop()
	if err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	sshc := ssh.NewClient(sc, chans, reqs)
	sf, err := sftp.NewClient(sshc, sftp.UseConcurrentReads(true), sftp.UseConcurrentWrites(true))
	if err != nil {
		sshc.Close()
		return nil, fmt.Errorf("start sftp: %w", err)
	}
	home, err := sf.Getwd()
	if err != nil || home == "" {
		home = "/"
	}
	c := &Client{ssh: sshc, sftp: sf, home: home, done: make(chan struct{})}
	go c.keepAlive()
	return c, nil
}

func currentUser() string {
	for _, k := range []string{"USER", "USERNAME"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return "root"
}

// Keepalive timing: a request every keepAliveEvery, and a connection whose server has not
// answered within keepAliveWait is closed, so a dead link (Wi-Fi drop, VPN reconnect) is
// noticed in under a minute instead of after the OS TCP timeout.
var (
	keepAliveEvery = 15 * time.Second
	keepAliveWait  = 15 * time.Second
)

func (c *Client) keepAlive() {
	t := time.NewTicker(keepAliveEvery)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			reply := make(chan error, 1)
			go func() {
				_, _, err := c.ssh.SendRequest("keepalive@openssh.com", true, nil)
				reply <- err
			}()
			select {
			case err := <-reply:
				if err != nil {
					c.Close()
					return
				}
			case <-time.After(keepAliveWait):
				c.Close()
				return
			case <-c.done:
				return
			}
		}
	}
}

// ErrConnectionClosed is returned when a call was abandoned because its context ended;
// the connection is closed so the call cannot keep the caller waiting.
var ErrConnectionClosed = errors.New("connection closed")

// do runs fn (which uses the SFTP session) but stops waiting when ctx ends. pkg/sftp calls
// take no context, so a call still running a moment after ctx ends is treated as stuck on
// a dead link: the connection is closed, which makes the blocked call fail, and the pool
// dials a fresh connection next time.
func (c *Client) do(ctx context.Context, fn func() error) error {
	if ctx == nil {
		return fn()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return err // finished during the grace period
	case <-time.After(stuckGrace):
	}
	c.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return fmt.Errorf("%w: %w", ErrConnectionClosed, ctx.Err())
}

// stuckGrace is how long a call may keep running after its context ended before the
// connection is closed under it.
var stuckGrace = time.Second

// guard closes the connection when ctx ends and the transfer has not stopped on its own
// within a few seconds (it checks ctx between chunks, so a healthy one stops at once).
func (c *Client) guard(ctx context.Context) (release func()) {
	if ctx == nil {
		return func() {}
	}
	finished := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		select {
		case <-finished:
		case <-time.After(3 * stuckGrace):
			c.Close()
		}
	})
	return func() {
		close(finished)
		stop()
	}
}

func (c *Client) alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Close ends the connection. It is safe to call more than once and from several
// goroutines (the keepalive, a timed-out call, and a canceled transfer may all close it).
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		close(c.done)
		c.sftp.Close()
		c.ssh.Close()
	})
}

// Home is the remote login directory.
func (c *Client) Home() string { return c.home }

// Resolve expands "~" / "~/..." and cleans the path.
func (c *Client) Resolve(p string) string {
	switch {
	case p == "" || p == "~":
		return c.home
	case len(p) > 1 && p[:2] == "~/":
		return path.Join(c.home, p[2:])
	}
	return path.Clean(p)
}

// List returns the entries of dir with metadata; symlinks to folders are navigable.
func (c *Client) List(ctx context.Context, dir string) (string, []Entry, error) {
	dir = c.Resolve(dir)
	var infos []os.FileInfo
	err := c.do(ctx, func() error {
		var err error
		infos, err = c.sftp.ReadDirContext(ctx, dir)
		return err
	})
	if err != nil {
		return dir, nil, err
	}
	out := make([]Entry, 0, len(infos))
	for _, fi := range infos {
		e := Entry{Name: fi.Name(), Path: path.Join(dir, fi.Name()), IsDir: fi.IsDir(), Size: fi.Size(), ModTime: fi.ModTime(), Mode: fi.Mode()}
		if fi.Mode()&os.ModeSymlink != 0 {
			e.IsLink = true
			if t, err := c.sftp.Stat(e.Path); err == nil {
				e.IsDir = t.IsDir()
			}
		}
		out = append(out, e)
	}
	return dir, out, nil
}

// Exists reports whether p exists (without following a final symlink).
func (c *Client) Exists(ctx context.Context, p string) (bool, error) {
	var ok bool
	err := c.do(ctx, func() error {
		_, err := c.sftp.Lstat(c.Resolve(p))
		switch {
		case err == nil:
			ok = true
		case errors.Is(err, os.ErrNotExist):
		default:
			return err
		}
		return nil
	})
	return ok, err
}

// IsDir reports whether p is a folder (following symlinks).
func (c *Client) IsDir(p string) bool {
	fi, err := c.sftp.Stat(c.Resolve(p))
	return err == nil && fi.IsDir()
}

// ReadHead returns up to n bytes from the start of a file.
func (c *Client) ReadHead(ctx context.Context, p string, n int64) ([]byte, error) {
	var out []byte
	err := c.do(ctx, func() error {
		f, err := c.sftp.Open(c.Resolve(p))
		if err != nil {
			return err
		}
		defer f.Close()
		out, err = io.ReadAll(io.LimitReader(f, n))
		return err
	})
	return out, err
}

// RemoveAll deletes a file or folder tree.
func (c *Client) RemoveAll(ctx context.Context, p string) error {
	p = c.Resolve(p)
	if p == "/" || p == c.home {
		return fmt.Errorf("refusing to delete %s", p)
	}
	return c.do(ctx, func() error { return c.sftp.RemoveAll(p) })
}

// Rename renames old to new, refusing to replace an existing item.
func (c *Client) Rename(ctx context.Context, oldPath, newPath string) error {
	oldPath, newPath = c.Resolve(oldPath), c.Resolve(newPath)
	if ok, err := c.Exists(ctx, newPath); err != nil {
		return err
	} else if ok {
		return fmt.Errorf("destination already exists: %s", newPath)
	}
	return c.do(ctx, func() error { return c.sftp.Rename(oldPath, newPath) })
}

// Replace moves staged over dst (used for safe overwrites). A file is replaced in one
// atomic step when the server supports POSIX renames; otherwise dst is moved aside first
// and restored if the swap fails, so it is never lost.
func (c *Client) Replace(ctx context.Context, staged, dst string) error {
	return c.do(ctx, func() error { return c.replace(staged, dst) })
}

func (c *Client) replace(staged, dst string) error {
	staged, dst = c.Resolve(staged), c.Resolve(dst)
	if fi, err := c.sftp.Lstat(dst); err == nil && !fi.IsDir() {
		if err := c.sftp.PosixRename(staged, dst); err == nil {
			return nil
		}
	}
	backup := path.Join(path.Dir(dst), "."+path.Base(dst)+".bc-old-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := c.sftp.Rename(dst, backup); err != nil {
		return fmt.Errorf("prepare overwrite of %s: %w", dst, err)
	}
	if err := c.sftp.Rename(staged, dst); err != nil {
		_ = c.sftp.Rename(backup, dst)
		return fmt.Errorf("overwrite %s: %w", dst, err)
	}
	if err := c.sftp.RemoveAll(backup); err != nil {
		return fmt.Errorf("remove previous %s: %w", dst, err)
	}
	return nil
}

// EntryKind classifies a path without following a final symlink.
type EntryKind int

const (
	KindNone EntryKind = iota // does not exist
	KindFile                  // a file, symlink, or other non-folder
	KindDir
)

// Kind reports whether p is missing, a file, or a folder (a final symlink counts as a file).
func (c *Client) Kind(ctx context.Context, p string) (EntryKind, error) {
	kind := KindNone
	err := c.do(ctx, func() error {
		fi, err := c.sftp.Lstat(c.Resolve(p))
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return err
		case fi.IsDir():
			kind = KindDir
		default:
			kind = KindFile
		}
		return nil
	})
	return kind, err
}

// Create makes an empty file (or a folder tree when dir is true); files are never truncated.
func (c *Client) Create(ctx context.Context, p string, dir bool) error {
	return c.do(ctx, func() error { return c.create(p, dir) })
}

func (c *Client) create(p string, dir bool) error {
	p = c.Resolve(p)
	if dir {
		return c.sftp.MkdirAll(p)
	}
	if err := c.sftp.MkdirAll(path.Dir(p)); err != nil {
		return err
	}
	f, err := c.sftp.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return err
	}
	return f.Close()
}

// TreeSize sums file sizes under p (0 when ctx ends first).
func (c *Client) TreeSize(ctx context.Context, p string) int64 {
	var total int64
	_ = c.do(ctx, func() error {
		w := c.sftp.Walk(c.Resolve(p))
		for w.Step() {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if w.Err() == nil && !w.Stat().IsDir() {
				total += w.Stat().Size()
			}
		}
		return nil
	})
	return total
}

// Transfer carries cancellation, pause checkpoints, and byte progress for copies.
type Transfer struct {
	Ctx        context.Context
	Checkpoint func() error // called between chunks; return an error to abort (pause waits here)
	Progress   func(n int64)
}

func (t Transfer) check() error {
	if t.Checkpoint != nil {
		if err := t.Checkpoint(); err != nil {
			return err
		}
	}
	if t.Ctx != nil && t.Ctx.Err() != nil {
		return t.Ctx.Err()
	}
	return nil
}

func (t Transfer) copy(dst io.Writer, src io.Reader) error {
	buf := make([]byte, 256<<10)
	for {
		if err := t.check(); err != nil {
			return err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
			if t.Progress != nil {
				t.Progress(int64(n))
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// Upload copies a local file or folder tree to remote path dst (which must not exist).
// A transfer stuck in a stalled write after t.Ctx ends closes the connection.
func (c *Client) Upload(t Transfer, src, dst string) error {
	defer c.guard(t.Ctx)()
	return c.upload(t, src, dst)
}

func (c *Client) upload(t Transfer, src, dst string) error {
	dst = c.Resolve(dst)
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := c.sftp.MkdirAll(dst); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := c.upload(t, filepath.Join(src, e.Name()), path.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		_ = c.sftp.Chmod(dst, info.Mode().Perm())
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := c.sftp.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return err
	}
	if err := t.copy(out, in); err != nil {
		out.Close()
		_ = c.sftp.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = c.sftp.Remove(dst)
		return err
	}
	_ = c.sftp.Chmod(dst, info.Mode().Perm())
	_ = c.sftp.Chtimes(dst, info.ModTime(), info.ModTime())
	return nil
}

// Download copies a remote file or folder tree to local path dst (which must not exist).
// A transfer stuck in a stalled read after t.Ctx ends closes the connection.
func (c *Client) Download(t Transfer, src, dst string) error {
	defer c.guard(t.Ctx)()
	return c.download(t, src, dst)
}

func (c *Client) download(t Transfer, src, dst string) error {
	src = c.Resolve(src)
	info, err := c.sftp.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		infos, err := c.sftp.ReadDir(src)
		if err != nil {
			return err
		}
		for _, fi := range infos {
			if err := c.download(t, path.Join(src, fi.Name()), filepath.Join(dst, fi.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := c.sftp.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	if err := t.copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
	return nil
}

// Run executes a command and returns its standard output.
func (c *Client) Run(ctx context.Context, cmd string) ([]byte, error) {
	s, err := c.ssh.NewSession()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	var out, errOut bytes.Buffer
	s.Stdout, s.Stderr = &out, &errOut
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	select {
	case err := <-done:
		if err != nil && errOut.Len() > 0 {
			return out.Bytes(), fmt.Errorf("%w: %s", err, bytes.TrimSpace(errOut.Bytes()))
		}
		return out.Bytes(), err
	case <-ctx.Done():
		_ = s.Signal(ssh.SIGKILL)
		return nil, ctx.Err()
	}
}

// DiskUsage reports total and free bytes for the file system holding p.
func (c *Client) DiskUsage(p string) (total, free uint64, err error) {
	vfs, err := c.sftp.StatVFS(c.Resolve(p))
	if err != nil {
		return 0, 0, err
	}
	return vfs.TotalSpace(), vfs.FreeSpace(), nil
}
