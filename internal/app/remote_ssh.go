package app

import (
	"bytes"
	tea "charm.land/bubbletea/v2"
	"context"
	"errors"
	"fmt"
	stdfs "io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/safeexec"
)

// sshQuickTimeout bounds short remote commands (listing, stat, delete) so a stalled host
// cannot hang the caller indefinitely.
const sshQuickTimeout = 20 * time.Second

func sshTarget(c remote.Profile) string {
	if isToolConn(c) {
		return toolConnLabel(c)
	}
	if c.User != "" {
		return c.User + "@" + c.Host
	}
	return c.Host
}

func sshPort(c remote.Profile) int {
	if c.Port <= 0 {
		return 22
	}
	return c.Port
}

// sshCommonOpts returns options shared by ssh and scp. BatchMode prevents password prompts
// from being written into the TUI; authentication must come from the agent or key file.
func sshCommonOpts(c remote.Profile) []string {
	opts := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=5"}
	if key := strings.TrimSpace(c.KeyPath); key != "" {
		opts = append(opts, "-i", expandHomePath(key))
	}
	return opts
}

// sshCommandArgs builds ssh arguments; "--" stops option parsing so a host can never be read as a flag.
func sshCommandArgs(c remote.Profile, remoteCmd string, extra ...string) []string {
	args := append(sshCommonOpts(c), "-p", strconv.Itoa(sshPort(c)))
	args = append(args, extra...)
	return append(args, "--", sshTarget(c), remoteCmd)
}

func runSSH(ctx context.Context, c remote.Profile, remoteCmd string) ([]byte, error) {
	if strings.TrimSpace(c.Host) == "" {
		return nil, errors.New("missing host")
	}
	cmd := safeexec.CommandContext(ctx, "ssh", sshCommandArgs(c, remoteCmd)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// ErrWaitDelay: the command succeeded, but ssh's shared connection still runs.
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if ctx.Err() != nil {
			return nil, ops.ErrCanceled
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.Bytes(), &sshError{msg: msg, err: err}
	}
	return stdout.Bytes(), nil
}

type sshError struct {
	msg string
	err error
}

func (e *sshError) Error() string { return e.msg }
func (e *sshError) Unwrap() error { return e.err }

// exitCode returns the remote command's exit status, or -1 if unavailable.
func exitCode(err error) int {
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode()
	}
	return -1
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// remoteShellPath quotes a remote path for a POSIX shell while still expanding a leading "~".
func remoteShellPath(p string) string {
	switch {
	case p == "" || p == "~":
		return `"$HOME"`
	case strings.HasPrefix(p, "~/"):
		return `"$HOME"/` + shellQuote(strings.TrimPrefix(p, "~/"))
	default:
		return shellQuote(p)
	}
}

// scpRemotePath converts a pane remote path into an scp path (relative paths resolve from $HOME).
func scpRemotePath(p string) string {
	switch {
	case p == "" || p == "~":
		return "."
	case strings.HasPrefix(p, "~/"):
		return strings.TrimPrefix(p, "~/")
	default:
		return p
	}
}

func buildSSHPanePath(key, remotePath string) string {
	if remotePath == "" {
		remotePath = "~"
	}
	return "ssh://" + key + "|" + remotePath
}

// resolveSSHPanePath splits an ssh pane path into its profile and remote path. The key itself
// contains "|" separators, so the remote path is everything after the key of a known connection.
func (m *model) resolveSSHPanePath(p string) (remote.Profile, string, bool) {
	raw := strings.TrimPrefix(p, "ssh://")
	if strings.HasPrefix(raw, "tool:") {
		// Tool connections are described by their key alone.
		key, rp, ok := strings.Cut(raw, "|")
		if !ok {
			return remote.Profile{}, "", false
		}
		c, ok := parseToolConnKey(key)
		return c, rp, ok
	}
	for _, c := range m.cfg.Connections {
		if rp, ok := strings.CutPrefix(raw, connectionKey(c)+"|"); ok {
			return c, rp, true
		}
	}
	for _, d := range discoverDefaultConnections() {
		if rp, ok := strings.CutPrefix(raw, connectionKey(d.profile)+"|"); ok {
			return d.profile, rp, true
		}
	}
	return remote.Profile{}, "", false
}

func isSSHPathForConnection(p string, key string) bool {
	if key == "" || !strings.HasPrefix(p, "ssh://") {
		return false
	}
	return strings.HasPrefix(strings.TrimPrefix(p, "ssh://"), key+"|")
}

func sshListDir(c remote.Profile, remotePath string) ([]string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sshQuickTimeout)
	defer cancel()
	// -L marks symlinks to directories with a trailing "/" so they are navigable.
	cmdStr := "cd -- " + remoteShellPath(remotePath) + " && pwd && LC_ALL=C ls -1ApL 2>/dev/null"
	out, err := runSSH(ctx, c, cmdStr)
	if err != nil && len(out) == 0 {
		return nil, "", err
	}
	lines := strings.Split(string(bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n"))), "\n")
	cwd := strings.TrimSpace(lines[0])
	if cwd == "" {
		cwd = remotePath
	}
	entries := make([]string, 0, len(lines))
	for _, ln := range lines[1:] {
		ln = strings.TrimRight(ln, "\r")
		if strings.TrimSpace(ln) == "" {
			continue
		}
		entries = append(entries, ln)
	}
	return entries, cwd, nil
}

func sshReadFileHead(c remote.Profile, rp string, maxBytes int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sshQuickTimeout)
	defer cancel()
	return runSSH(ctx, c, "head -c "+strconv.Itoa(maxBytes)+" -- "+remoteShellPath(rp))
}

// navigateToSSHProfile opens the profile's home folder; connecting (and any prompts) happen
// in the background listing, whose errors appear in the pane.
func (m *model) navigateToSSHProfile(c remote.Profile, addHistory bool) bool {
	if err := m.validateSSHProfile(c); err != nil {
		m.status = uiText("m_err_invalid_ssh_connection", map[string]any{"Error": err.Error()}, "Invalid SSH connection: "+err.Error())
		return false
	}
	m.navigateTo(m.active(), buildSSHPanePath(connectionKey(c), "~"), addHistory)
	m.status = uiText("m_status_connecting", map[string]any{"Host": sshTarget(c)}, "Connecting to "+sshTarget(c)+"...")
	return true
}

func (m *model) validateSSHProfile(c remote.Profile) error {
	if isToolConn(c) {
		return validateToolProfile(c)
	}
	if strings.TrimSpace(c.Host) == "" {
		return errors.New(uiText("m_err_ssh_host_required", nil, "SSH host is required"))
	}
	if strings.HasPrefix(c.Host, "-") || strings.HasPrefix(c.User, "-") {
		return errors.New(uiText("m_err_ssh_host_invalid", nil, "SSH host and user must not start with '-'"))
	}
	if c.Port < 0 || c.Port > 65535 {
		return errors.New(uiText("m_err_invalid_ssh_port", nil, "Invalid SSH port. Use a number between 1 and 65535"))
	}
	if strings.TrimSpace(c.KeyPath) != "" {
		if _, err := os.Stat(expandHomePath(c.KeyPath)); err != nil {
			return fmt.Errorf("%s: %v", uiText("m_err_ssh_key_not_found", nil, "SSH private key not found"), err)
		}
	}
	return nil
}

// remoteExists reports whether rp exists on the host.
func remoteExists(ctx context.Context, c remote.Profile, rp string) (bool, error) {
	_, err := runSSH(ctx, c, "test -e "+remoteShellPath(rp)+" || test -L "+remoteShellPath(rp))
	if err == nil {
		return true, nil
	}
	if exitCode(err) == 1 {
		return false, nil
	}
	return false, err
}

// endpoint is one side of a transfer: either a local path or a path on an ssh host.
type endpoint struct {
	remote bool
	prof   remote.Profile
	path   string // local absolute path or remote path
}

func (m *model) endpointOf(p string) (endpoint, error) {
	if !strings.HasPrefix(p, "ssh://") {
		return endpoint{path: p}, nil
	}
	c, rp, ok := m.resolveSSHPanePath(p)
	if !ok {
		return endpoint{}, fmt.Errorf("invalid ssh path: %s", p)
	}
	return endpoint{remote: true, prof: c, path: rp}, nil
}

// side wraps an endpoint with the operations a transfer needs on it.
type side struct {
	endpoint
	fsys remoteFS // nil for local
}

func (s side) join(name string) string {
	if s.remote {
		return path.Join(s.fsys.resolve(s.path), name)
	}
	return filepath.Join(s.path, name)
}

func (s side) base() string {
	if s.remote {
		return path.Base(s.fsys.resolve(s.path))
	}
	return filepath.Base(s.path)
}

func (s side) exists(ctx context.Context, p string) (bool, error) {
	if s.remote {
		return s.fsys.exists(ctx, p)
	}
	_, err := os.Lstat(p)
	return err == nil, nil
}

func (s side) size(ctx context.Context, p string) int64 {
	if s.remote {
		return s.fsys.treeSize(ctx, p)
	}
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d stdfs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return filepath.SkipAll
		}
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// stat returns size and modification time of p on this side.
func (s side) stat(ctx context.Context, p string) (int64, time.Time, error) {
	if s.remote {
		return s.fsys.stat(ctx, p)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return 0, time.Time{}, err
	}
	return fi.Size(), fi.ModTime(), nil
}

// label names p for the user: the path itself locally, "host:path" remotely.
func (s side) label(p string) string {
	if s.remote {
		return sshTarget(s.prof) + ":" + p
	}
	return p
}

// at returns the side positioned at p (a path on the same host).
func (s side) at(p string) side {
	s.path = p
	return s
}

func (s side) joinAt(dir, name string) string {
	if s.remote {
		return path.Join(s.fsys.resolve(dir), name)
	}
	return filepath.Join(dir, name)
}

// kind reports whether p is missing, a file, or a folder (a final symlink is a file).
func (s side) kind(ctx context.Context, p string) (remote.EntryKind, error) {
	if s.remote {
		return s.fsys.kind(ctx, p)
	}
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, stdfs.ErrNotExist):
		return remote.KindNone, nil
	case err != nil:
		return remote.KindNone, err
	case fi.IsDir():
		return remote.KindDir, nil
	}
	return remote.KindFile, nil
}

// children lists the names inside the folder p.
func (s side) children(ctx context.Context, p string) ([]string, error) {
	if s.remote {
		_, entries, err := s.fsys.list(ctx, p)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name)
		}
		return names, nil
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

// sibling returns an unused hidden name next to p for staging ("." + base + "." + tag + "-n").
func (s side) sibling(p, tag string) string {
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	if s.remote {
		rp := s.fsys.resolve(p)
		return path.Join(path.Dir(rp), "."+path.Base(rp)+"."+tag+"-"+stamp)
	}
	return filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+"."+tag+"-"+stamp)
}

// removeDir deletes the folder p only when it is empty.
func (s side) removeDir(ctx context.Context, p string) error {
	if s.remote {
		return s.fsys.removeDir(ctx, p)
	}
	return os.Remove(p)
}

// real resolves the links in p where that is possible, to compare two paths of one side.
func (s side) real(ctx context.Context, p string) string {
	if !s.remote {
		return ops.RealPath(p)
	}
	p = path.Clean("/" + s.fsys.resolve(p))
	if r, ok := s.fsys.(interface {
		realPath(ctx context.Context, rp string) string
	}); ok {
		// Resolve the folder only: a final link is an item of its own.
		return path.Join(r.realPath(ctx, path.Dir(p)), path.Base(p))
	}
	return p
}

// nameOK refuses a server's item name that this computer cannot hold: on Windows a "\" or
// ".." in it would lead out of the destination.
func (s side) nameOK(name string) error {
	if !s.remote && !remote.LocalName(name) {
		return fmt.Errorf("%s: %s", safeName(name), remote.SkipBadName)
	}
	return nil
}

func (s side) removeAll(ctx context.Context, p string) error {
	if s.remote {
		return s.fsys.removeAll(ctx, p)
	}
	return ops.DeletePath(p)
}

// nextFree returns "name (n).ext" variants until one does not exist on s.
func (s side) nextFree(ctx context.Context, p string) (string, error) {
	dir, base := path.Split(filepath.ToSlash(p))
	if !s.remote {
		dir, base = filepath.Split(p)
	}
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem, ext = base, ""
	}
	for i := 1; i < 10000; i++ {
		candidate := dir + fmt.Sprintf("%s (%d)%s", stem, i, ext)
		ok, err := s.exists(ctx, candidate)
		if err != nil {
			return "", err
		}
		if !ok {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no free name for %s", p)
}

// executeSCPTask runs a copy/move where at least one side is remote, with progress, pause,
// cancellation, conflict policy (including per-item "ask"), and verified moves.
func (m *model) executeSCPTask(t ops.Task, ctl ops.Control) error {
	ctx := ctl.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	open := func(e endpoint) (side, error) {
		if !e.remote {
			return side{endpoint: e}, nil
		}
		fsys, err := openRemoteFS(ctx, m.remotePool, e.prof, m.prompter())
		return side{endpoint: e, fsys: fsys}, err
	}
	targetEP, err := m.endpointOf(t.Target)
	if err != nil {
		return err
	}
	target, err := open(targetEP)
	if err != nil {
		return err
	}
	prog := ops.Progress{TotalItems: len(t.Sources)}
	var progMu sync.Mutex // transfers and the size count report from several goroutines
	lastEmit := time.Time{}
	// update changes the progress and reports it (small steps at most ten times a second).
	update := func(force bool, f func(p *ops.Progress)) {
		progMu.Lock()
		f(&prog)
		p, now := prog, time.Now()
		if !force && now.Sub(lastEmit) < 100*time.Millisecond {
			progMu.Unlock()
			return
		}
		lastEmit = now
		progMu.Unlock()
		if ctl.Progress != nil {
			ctl.Progress(p)
		}
	}
	checkpoint := func() error {
		if ctl.Pause != nil {
			if err := ctl.Pause.Wait(ctx); err != nil {
				return ops.ErrCanceled
			}
		}
		if ctx.Err() != nil {
			return ops.ErrCanceled
		}
		return nil
	}
	sources := make([]side, 0, len(t.Sources))
	for _, s := range t.Sources {
		ep, err := m.endpointOf(s)
		if err != nil {
			return err
		}
		src, err := open(ep)
		if err != nil {
			return err
		}
		sources = append(sources, src)
	}
	// The total is counted while the transfer already runs; it must not delay the start or
	// the end.
	sizeCtx, stopSizing := context.WithCancel(ctx)
	defer stopSizing()
	go func() {
		var total int64
		for _, src := range sources {
			total += src.size(sizeCtx, src.path)
		}
		if sizeCtx.Err() == nil {
			update(false, func(p *ops.Progress) { p.TotalBytes = total })
		}
	}()
	x := &remoteXfer{ctx: ctx, ctl: ctl, target: target, kind: t.Type, update: update, checkpoint: checkpoint}
	x.tr = remote.Transfer{Ctx: ctx, Checkpoint: checkpoint, Skipped: x.skipped, Sync: t.Type == ops.TaskMove,
		Progress: func(n int64) { update(false, func(p *ops.Progress) { p.DoneBytes += n }) }}
	for i, src := range sources {
		if err := checkpoint(); err != nil {
			return err
		}
		if !src.remote && !target.remote {
			if err := ops.ExecuteTaskWithControl(ops.Task{Type: t.Type, Sources: []string{t.Sources[i]}, Target: t.Target, ConflictPolicy: t.ConflictPolicy}, ctl); err != nil {
				return err
			}
			continue
		}
		update(true, func(p *ops.Progress) { p.Current = t.Sources[i] })
		policy := t.ConflictPolicy
		if policy == "" {
			policy = ops.ConflictSkip
		}
		if err := target.nameOK(src.base()); err != nil {
			return err
		}
		dst := target.join(src.base())
		if x.sameHost(src) {
			from := src.real(ctx, src.path)
			switch to := target.real(ctx, dst); {
			case from == to:
				if t.Type != ops.TaskCopy || policy != ops.ConflictRename {
					return fmt.Errorf("source and destination are the same: %s", src.label(src.path))
				}
			case strings.HasPrefix(to, strings.TrimSuffix(from, "/")+"/"):
				return fmt.Errorf("cannot %s %s into itself", t.Type, src.label(src.path))
			case strings.HasPrefix(from, to+"/") && policy == ops.ConflictOverwrite && !x.isDir(src, src.path):
				return fmt.Errorf("refusing to overwrite %s: it contains the source", target.label(dst))
			}
		}
		if err := x.place(src, src.path, dst, policy, true); err != nil {
			return err
		}
		x.reportSkipped()
		update(true, func(p *ops.Progress) { p.DoneItems++ })
		if ctl.Done != nil {
			ctl.Done(t.Sources[i])
		}
	}
	return nil
}

// remoteXfer places items on the target side of a transfer with the same conflict rules
// as the local executor: existing folders are merged, and the policy applies per file.
type remoteXfer struct {
	ctx        context.Context
	ctl        ops.Control
	tr         remote.Transfer
	target     side
	kind       ops.TaskType
	update     func(force bool, f func(p *ops.Progress))
	checkpoint func() error

	mu       sync.Mutex
	left     int    // items left out since the current transfer began
	allLeft  int    // ... since the last report
	leftName string // one of them, with the reason
}

// skipped counts an item that a backend had to leave out of a folder.
func (x *remoteXfer) skipped(item, reason string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.allLeft == 0 {
		x.leftName = safeName(item) + " (" + reason + ")"
	}
	x.left++
	x.allLeft++
}

// reportSkipped tells the user what was left out of the item just transferred.
func (x *remoteXfer) reportSkipped() {
	x.mu.Lock()
	n, name := x.allLeft, x.leftName
	x.allLeft = 0
	x.mu.Unlock()
	if n == 0 || x.ctl.Note == nil {
		return
	}
	text := uiText("m_note_items_left_out", map[string]any{"Count": n, "Item": name}, fmt.Sprintf("%d item(s) left out, such as %s", n, name))
	if x.kind == ops.TaskMove {
		text += uiText("m_note_source_kept", nil, "; the source was kept")
	}
	x.ctl.Note(text)
}

// begin starts counting left-out items for one transfer.
func (x *remoteXfer) begin() {
	x.mu.Lock()
	x.left = 0
	x.mu.Unlock()
}

func (x *remoteXfer) incomplete() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.left > 0
}

func (x *remoteXfer) isDir(s side, p string) bool {
	k, err := s.kind(x.ctx, p)
	return err == nil && k == remote.KindDir
}

func (x *remoteXfer) addBytes(n int64) {
	x.update(true, func(p *ops.Progress) { p.DoneBytes += n })
}

// swapped handles the result of a replace: when only the old version could not be deleted,
// the new item is in place, and the user is told where the old one is.
func (x *remoteXfer) swapped(err error) error {
	if le, ok := errors.AsType[*ops.LeftoverError](err); ok {
		if x.ctl.Note != nil {
			x.ctl.Note(le.Error())
		}
		return nil
	}
	return err
}

func (x *remoteXfer) place(src side, sp, dst string, policy ops.ConflictPolicy, top bool) error {
	if err := x.checkpoint(); err != nil {
		return err
	}
	dk, err := x.target.kind(x.ctx, dst)
	if err != nil {
		return err
	}
	if dk == remote.KindNone {
		return x.transferNew(src, sp, dst)
	}
	sk, err := src.kind(x.ctx, sp)
	if err != nil {
		return err
	}
	if sk == remote.KindDir && dk == remote.KindDir && !(top && policy == ops.ConflictRename) {
		return x.merge(src, sp, dst, policy)
	}
	c := ops.Conflict{Src: src.label(sp), Dst: x.target.label(dst), SrcDir: sk == remote.KindDir, DstDir: dk == remote.KindDir}
	if p := policy; p == ops.ConflictAsk || p == ops.ConflictNewer {
		c.SrcSize, c.SrcTime, _ = src.stat(x.ctx, sp)
		c.DstSize, c.DstTime, _ = x.target.stat(x.ctx, dst)
	}
	p := policy
	if p == ops.ConflictAsk {
		p = ops.ConflictSkip
		if x.ctl.Ask != nil {
			ans, err := x.ctl.Ask(c)
			if err != nil {
				return err
			}
			if ans != "" && ans != ops.ConflictAsk {
				p = ans
			}
		}
	}
	switch c.Resolve(p) {
	case ops.ConflictSkip:
		x.addBytes(src.size(x.ctx, sp))
		return nil
	case ops.ConflictRename:
		final, err := x.target.nextFree(x.ctx, dst)
		if err != nil {
			return err
		}
		return x.transferNew(src, sp, final)
	case ops.ConflictOverwrite:
		if dk == remote.KindDir {
			return fmt.Errorf("cannot overwrite the folder %s with a file", dst)
		}
		if x.sameHost(src) && src.real(x.ctx, sp) == x.target.real(x.ctx, dst) {
			return fmt.Errorf("source and destination are the same: %s", src.label(sp))
		}
		if x.sameHost(src) && x.kind == ops.TaskMove {
			// A move within one server replaces the destination with a rename.
			if err := x.swapped(x.target.fsys.replace(x.ctx, sp, dst)); err == nil {
				x.addBytes(src.size(x.ctx, dst))
				return nil
			}
		}
		// Stage next to the destination and swap only once the copy is complete.
		staged := x.target.sibling(dst, "bc-new")
		x.begin()
		if err := x.stage(src, sp, staged); err != nil {
			_ = x.target.removeAll(context.Background(), staged)
			return err
		}
		if err := x.swapped(replaceOn(x.ctx, x.target, staged, dst)); err != nil {
			_ = x.target.removeAll(context.Background(), staged)
			return err
		}
		return x.finishMove(src, sp, dst)
	default:
		return fmt.Errorf("unknown conflict policy %q", p)
	}
}

// transferNew copies src to dst, which does not exist yet; a failed copy is removed again.
// Within one server a move is a rename and a copy runs on the server, so no data crosses
// the network; the relay through this machine is the fallback.
func (x *remoteXfer) transferNew(src side, sp, dst string) error {
	x.begin()
	if x.sameHost(src) {
		if x.kind == ops.TaskMove {
			if err := x.target.fsys.rename(x.ctx, sp, dst); err == nil {
				x.addBytes(src.size(x.ctx, dst))
				return nil
			}
		}
		// Someone else's item may have taken the name: it must not be removed as ours below.
		if ok, err := x.target.exists(x.ctx, dst); err != nil || ok {
			if err == nil {
				err = fmt.Errorf("%w: %s", ops.ErrExists, x.target.label(dst))
			}
			return err
		}
		if err := x.target.fsys.serverCopy(x.ctx, sp, dst); err == nil {
			x.addBytes(src.size(x.ctx, dst))
			return x.finishMove(src, sp, dst)
		}
		if x.ctx.Err() != nil {
			_ = x.target.removeAll(context.Background(), dst)
			return ops.ErrCanceled
		}
		_ = x.target.removeAll(context.Background(), dst) // partial server copy
	}
	if err := transferBetween(x.ctx, x.tr, src.at(sp), x.target, dst); err != nil {
		if !errors.Is(err, stdfs.ErrExist) {
			_ = x.target.removeAll(context.Background(), dst)
		}
		return err
	}
	return x.finishMove(src, sp, dst)
}

// sameHost reports a source on the target's own server (same connection).
func (x *remoteXfer) sameHost(src side) bool {
	return src.remote && x.target.remote && connectionKey(src.prof) == connectionKey(x.target.prof)
}

// stage writes src into the hidden staging path next to dst, on the server when possible.
func (x *remoteXfer) stage(src side, sp, staged string) error {
	if x.sameHost(src) {
		if err := x.target.fsys.serverCopy(x.ctx, sp, staged); err == nil {
			x.addBytes(src.size(x.ctx, staged))
			return nil
		}
		_ = x.target.removeAll(context.Background(), staged)
	}
	return transferBetween(x.ctx, x.tr, src.at(sp), x.target, staged)
}

// finishMove deletes a moved source once its copy is verified at dst. A source that could
// not be copied completely is kept.
func (x *remoteXfer) finishMove(src side, sp, dst string) error {
	if x.kind != ops.TaskMove || x.incomplete() {
		return nil
	}
	if ok, err := x.target.exists(x.ctx, dst); err != nil || !ok {
		return fmt.Errorf("move verification failed for %s -> %s", sp, dst)
	}
	if err := src.removeAll(x.ctx, sp); err != nil {
		return fmt.Errorf("copied but could not remove source %s: %w", sp, err)
	}
	return nil
}

// merge places each child of the folder sp inside the existing folder dst. A move removes
// the source folder afterwards unless skipped items were left in it.
func (x *remoteXfer) merge(src side, sp, dst string, policy ops.ConflictPolicy) error {
	names, err := src.children(x.ctx, sp)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, name := range names {
		item := src.joinAt(sp, name)
		if err := x.target.nameOK(name); err != nil {
			x.skipped(item, remote.SkipBadName)
			continue
		}
		if !x.target.remote && ops.CaseInsensitiveFS() {
			// "Readme" and "README" would replace each other here.
			if key := strings.ToLower(name); seen[key] {
				x.skipped(item, remote.SkipSameName)
				continue
			} else {
				seen[key] = true
			}
		}
		if err := x.place(src, src.joinAt(sp, name), x.target.joinAt(dst, name), policy, false); err != nil {
			return err
		}
	}
	if x.kind == ops.TaskMove {
		if left, err := src.children(x.ctx, sp); err == nil && len(left) == 0 {
			// Only an empty folder goes: a listing may not show everything (a link to
			// nothing, an unreadable item).
			if err := src.removeDir(x.ctx, sp); err != nil && x.ctl.Note != nil {
				x.ctl.Note(uiText("m_note_folder_kept", map[string]any{"Path": src.label(sp), "Error": err.Error()},
					fmt.Sprintf("the folder %s was kept: %v", src.label(sp), err)))
			}
		}
	}
	return nil
}

// relayed counts transfers staged through this machine (tests check same-server moves skip it).
var relayed atomic.Int64

// transferBetween copies src (file or folder) to the exact path dst on target.
// Remote-to-remote transfers are staged through a private local temp folder.
func transferBetween(ctx context.Context, tr remote.Transfer, src, target side, dst string) error {
	switch {
	case !src.remote && target.remote:
		return target.fsys.upload(tr, src.path, dst)
	case src.remote && !target.remote:
		return src.fsys.download(tr, src.path, dst)
	case src.remote && target.remote:
		relayed.Add(1)
		tmp, err := os.MkdirTemp("", "bc-relay-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		local := filepath.Join(tmp, "item") // the real name may not be possible here
		half := tr
		if tr.Progress != nil {
			half.Progress = func(n int64) { tr.Progress(n / 2) } // each byte crosses twice
		}
		if err := src.fsys.download(half, src.path, local); err != nil {
			return err
		}
		return target.fsys.upload(half, local, dst)
	}
	return errors.New("local-to-local transfer routed to remote executor")
}

// replaceOn swaps staged in for dst on s; dst is restored if the swap fails.
func replaceOn(ctx context.Context, s side, staged, dst string) error {
	if s.remote {
		return s.fsys.replace(ctx, staged, dst)
	}
	return ops.ReplaceWith(staged, dst)
}

// scpTransfer copies src to the exact destination path dst (one side must be remote).
// Local paths are passed relative to the command's working directory, so Windows drive
// letters ("C:\...") can never be mistaken for an scp host.
func scpTransfer(ctx context.Context, src, dst endpoint) error {
	prof := src.prof
	if dst.remote {
		prof = dst.prof
	}
	args := append(sshCommonOpts(prof), "-r", "-p", "-P", strconv.Itoa(sshPort(prof)), "--")
	var dir string
	if src.remote {
		args = append(args, sshTarget(src.prof)+":"+scpRemotePath(src.path))
	} else {
		dir = filepath.Dir(src.path)
		args = append(args, "./"+filepath.Base(src.path))
	}
	if dst.remote {
		args = append(args, sshTarget(dst.prof)+":"+scpRemotePath(dst.path))
	} else {
		dir = filepath.Dir(dst.path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		args = append(args, "./"+filepath.Base(dst.path))
	}
	cmd := safeexec.CommandContext(ctx, "scp", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if ctx.Err() != nil {
			return ops.ErrCanceled
		}
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// remoteDownloadedMsg reports a remote file copied to a private temp folder for viewing.
type remoteDownloadedMsg struct {
	Remote, Local string
	Err           error
}

// downloadForViewCmd copies a remote file to a temp folder in the background; the file is
// opened read-only when it arrives.
func (m *model) downloadForViewCmd(remotePath string) (tea.Cmd, error) {
	c, rp, ok := m.resolveSSHPanePath(remotePath)
	if !ok {
		return nil, fmt.Errorf("invalid ssh path: %s", remotePath)
	}
	pool, ask := m.remotePool, m.prompter()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		fsys, err := openRemoteFS(ctx, pool, c, ask)
		if err != nil {
			return remoteDownloadedMsg{Remote: remotePath, Err: err}
		}
		local, err := remoteDownloadTemp(ctx, fsys, rp)
		return remoteDownloadedMsg{Remote: remotePath, Local: local, Err: err}
	}, nil
}
