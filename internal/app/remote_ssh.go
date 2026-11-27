package app

import (
	"bytes"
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
	"time"

	"github.com/arash/bc/internal/ops"
	"github.com/arash/bc/internal/remote"
)

// sshQuickTimeout bounds short remote commands (listing, stat, delete) so a stalled host
// cannot hang the caller indefinitely.
const sshQuickTimeout = 20 * time.Second

func sshTarget(c remote.Profile) string {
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
	cmd := exec.CommandContext(ctx, "ssh", sshCommandArgs(c, remoteCmd)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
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

// deleteRemotePath removes a remote file or directory. Home and root are never deletable.
func (m *model) deleteRemotePath(p string) error {
	c, rp, ok := m.resolveSSHPanePath(p)
	if !ok {
		return fmt.Errorf("invalid ssh path: %s", p)
	}
	if !m.isOperablePath(p) {
		return fmt.Errorf("refusing to delete %s", rp)
	}
	fsys, ctx, cancel, err := m.syncRemoteFS(c)
	if err != nil {
		return err
	}
	defer cancel()
	return fsys.removeAll(ctx, rp)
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

func (s side) size(p string) int64 {
	if s.remote {
		return s.fsys.treeSize(p)
	}
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d stdfs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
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
	emit := func() {
		if ctl.Progress != nil {
			ctl.Progress(prog)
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
		prog.TotalBytes += src.size(src.path)
	}
	lastEmit := time.Time{}
	tr := remote.Transfer{Ctx: ctx, Checkpoint: checkpoint, Progress: func(n int64) {
		prog.DoneBytes += n
		if time.Since(lastEmit) > 100*time.Millisecond {
			lastEmit = time.Now()
			emit()
		}
	}}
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
		prog.Current = t.Sources[i]
		emit()
		dst := target.join(src.base())
		policy := t.ConflictPolicy
		exists, err := target.exists(ctx, dst)
		if err != nil {
			return err
		}
		if exists && policy == ops.ConflictAsk {
			policy = ops.ConflictSkip
			if ctl.Ask != nil {
				p, err := ctl.Ask(t.Sources[i], dst)
				if err != nil {
					return err
				}
				if p != "" && p != ops.ConflictAsk {
					policy = p
				}
			}
		}
		final := dst
		if exists {
			switch policy {
			case ops.ConflictOverwrite:
				// Stage next to the destination and swap only once the copy is complete.
				final = target.join("." + src.base() + fmt.Sprintf(".bc-new-%d", time.Now().UnixNano()))
			case ops.ConflictRename:
				if final, err = target.nextFree(ctx, dst); err != nil {
					return err
				}
			default:
				prog.DoneItems++
				prog.DoneBytes += src.size(src.path)
				emit()
				continue
			}
		}
		if err := transferBetween(ctx, tr, src, target, final); err != nil {
			_ = target.removeAll(context.Background(), final)
			return err
		}
		if final != dst && policy == ops.ConflictOverwrite {
			if err := replaceOn(ctx, target, final, dst); err != nil {
				return err
			}
		}
		if t.Type == ops.TaskMove {
			if ok, err := target.exists(ctx, dst); err != nil || !ok {
				return fmt.Errorf("move verification failed for %s -> %s", t.Sources[i], dst)
			}
			if err := src.removeAll(ctx, src.path); err != nil {
				return fmt.Errorf("copied but could not remove source %s: %w", t.Sources[i], err)
			}
		}
		prog.DoneItems++
		emit()
	}
	return nil
}

// transferBetween copies src (file or folder) to the exact path dst on target.
// Remote-to-remote transfers are staged through a private local temp folder.
func transferBetween(ctx context.Context, tr remote.Transfer, src, target side, dst string) error {
	switch {
	case !src.remote && target.remote:
		return target.fsys.upload(tr, src.path, dst)
	case src.remote && !target.remote:
		return src.fsys.download(tr, src.path, dst)
	case src.remote && target.remote:
		tmp, err := os.MkdirTemp("", "bc-relay-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		local := filepath.Join(tmp, src.base())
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

func replaceOn(ctx context.Context, s side, staged, dst string) error {
	if s.remote {
		return s.fsys.replace(ctx, staged, dst)
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return os.Rename(staged, dst)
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
	cmd := exec.CommandContext(ctx, "scp", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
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

func (m *model) downloadRemoteToTemp(remotePath string) (string, error) {
	c, rp, ok := m.resolveSSHPanePath(remotePath)
	if !ok {
		return "", fmt.Errorf("invalid ssh path: %s", remotePath)
	}
	fsys, ctx, cancel, err := m.syncRemoteFS(c)
	if err != nil {
		return "", err
	}
	defer cancel()
	return remoteDownloadTemp(ctx, fsys, rp)
}
