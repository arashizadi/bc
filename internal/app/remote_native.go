package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/fs"
	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
)

// remoteFS is the set of remote operations bc needs. The native implementation uses
// SSH+SFTP directly (RFC J2–J5); the CLI implementation drives the ssh/scp binaries and is
// used for hosts that need ProxyJump/ProxyCommand or are configured with backend: cli.
type remoteFS interface {
	list(ctx context.Context, rp string) (dir string, entries []remote.Entry, err error)
	exists(ctx context.Context, rp string) (bool, error)
	kind(ctx context.Context, rp string) (remote.EntryKind, error)
	// stat returns size and modification time (without following a final symlink).
	stat(ctx context.Context, rp string) (size int64, mod time.Time, err error)
	readHead(ctx context.Context, rp string, n int64) ([]byte, error)
	removeAll(ctx context.Context, rp string) error
	// removeDir deletes a folder only when it is empty.
	removeDir(ctx context.Context, rp string) error
	rename(ctx context.Context, oldPath, newPath string) error
	create(ctx context.Context, rp string, dir bool) error
	upload(t remote.Transfer, local, rp string) error
	download(t remote.Transfer, rp, local string) error
	replace(ctx context.Context, staged, dst string) error
	// serverCopy copies src to dst on the server itself (dst must not exist).
	serverCopy(ctx context.Context, src, dst string) error
	treeSize(ctx context.Context, rp string) int64
	resolve(rp string) string
}

// swapLeftoverExit is the exit status of the swap scripts when the new item is in place but
// the previous one could not be deleted.
const swapLeftoverExit = 5

// useCLI reports whether a profile must go through the ssh/scp binaries.
func useCLI(c remote.Profile) bool {
	switch strings.ToLower(c.Backend) {
	case "cli":
		return true
	case "native":
		return false
	}
	for _, h := range remote.LoadSSHConfig() {
		if h.NeedsCLI && (strings.EqualFold(h.Alias, c.Host) || strings.EqualFold(h.Alias, c.Name)) {
			return true
		}
	}
	return false
}

// openRemoteFS returns a backend for c. ask may be nil, in which case only agent and key
// authentication are attempted (used on the UI goroutine, which must never block on a prompt).
func openRemoteFS(ctx context.Context, pool *remote.Pool, c remote.Profile, ask remote.Prompter) (remoteFS, error) {
	if isToolConn(c) {
		return openToolFS(c)
	}
	if useCLI(c) || pool == nil {
		return cliFS{prof: c}, nil
	}
	client, err := pool.Get(ctx, connectionKey(c), c, ask)
	if err != nil {
		return nil, err
	}
	return nativeFS{c: client}, nil
}

// remoteDoneMsg reports a background remote operation (rename, create) that finished.
type remoteDoneMsg struct {
	Op   string // "rename" or "create"
	Name string
	Err  error
}

// remoteCmd runs fn against c in the background. Connecting may prompt through the UI (and
// waits for the answer); the operation itself is bounded by sshQuickTimeout.
func (m *model) remoteCmd(c remote.Profile, fn func(ctx context.Context, fsys remoteFS) error) func() error {
	pool, ask := m.remotePool, m.prompter()
	return func() error {
		dialCtx, cancelDial := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancelDial()
		fsys, err := openRemoteFS(dialCtx, pool, c, ask)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), sshQuickTimeout)
		defer cancel()
		return fn(ctx, fsys)
	}
}

type nativeFS struct{ c *remote.Client }

func (n nativeFS) list(ctx context.Context, rp string) (string, []remote.Entry, error) {
	return n.c.List(ctx, rp)
}
func (n nativeFS) exists(ctx context.Context, rp string) (bool, error) { return n.c.Exists(ctx, rp) }
func (n nativeFS) kind(ctx context.Context, rp string) (remote.EntryKind, error) {
	return n.c.Kind(ctx, rp)
}
func (n nativeFS) stat(ctx context.Context, rp string) (int64, time.Time, error) {
	return n.c.Stat(ctx, rp)
}
func (n nativeFS) readHead(ctx context.Context, rp string, max int64) ([]byte, error) {
	return n.c.ReadHead(ctx, rp, max)
}
func (n nativeFS) removeAll(ctx context.Context, rp string) error      { return n.c.RemoveAll(ctx, rp) }
func (n nativeFS) removeDir(ctx context.Context, rp string) error      { return n.c.RemoveDir(ctx, rp) }
func (n nativeFS) realPath(ctx context.Context, rp string) string      { return n.c.RealPath(ctx, rp) }
func (n nativeFS) rename(ctx context.Context, o, nw string) error      { return n.c.Rename(ctx, o, nw) }
func (n nativeFS) create(ctx context.Context, rp string, d bool) error { return n.c.Create(ctx, rp, d) }
func (n nativeFS) upload(t remote.Transfer, l, rp string) error        { return n.c.Upload(t, l, rp) }
func (n nativeFS) download(t remote.Transfer, rp, l string) error      { return n.c.Download(t, rp, l) }
func (n nativeFS) replace(ctx context.Context, s, d string) error      { return n.c.Replace(ctx, s, d) }
func (n nativeFS) serverCopy(ctx context.Context, src, dst string) error {
	return n.c.CopyOnServer(ctx, src, dst)
}
func (n nativeFS) treeSize(ctx context.Context, rp string) int64 { return n.c.TreeSize(ctx, rp) }
func (n nativeFS) resolve(rp string) string                      { return n.c.Resolve(rp) }

type cliFS struct{ prof remote.Profile }

func (c cliFS) list(ctx context.Context, rp string) (string, []remote.Entry, error) {
	names, cwd, err := sshListDir(c.prof, rp)
	if err != nil {
		return rp, nil, err
	}
	out := make([]remote.Entry, 0, len(names))
	for _, n := range names {
		clean := strings.TrimSuffix(n, "/")
		if clean == "" || clean == "." || clean == ".." {
			continue
		}
		out = append(out, remote.Entry{Name: clean, Path: path.Join(cwd, clean), IsDir: strings.HasSuffix(n, "/")})
	}
	return cwd, out, nil
}
func (c cliFS) exists(ctx context.Context, rp string) (bool, error) {
	return remoteExists(ctx, c.prof, rp)
}
func (c cliFS) kind(ctx context.Context, rp string) (remote.EntryKind, error) {
	q := remoteShellPath(rp)
	out, err := runSSH(ctx, c.prof, "if [ -L "+q+" ]; then echo f; elif [ -d "+q+" ]; then echo d; elif [ -e "+q+" ]; then echo f; else echo n; fi")
	if err != nil {
		return remote.KindNone, err
	}
	switch strings.TrimSpace(string(out)) {
	case "d":
		return remote.KindDir, nil
	case "f":
		return remote.KindFile, nil
	}
	return remote.KindNone, nil
}
func (c cliFS) stat(ctx context.Context, rp string) (int64, time.Time, error) {
	q := remoteShellPath(rp)
	// GNU stat first, then BSD stat.
	out, err := runSSH(ctx, c.prof, "stat -c '%s %Y' -- "+q+" 2>/dev/null || stat -f '%z %m' -- "+q)
	if err != nil {
		return 0, time.Time{}, err
	}
	var size, secs int64
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d", &size, &secs); err != nil {
		return 0, time.Time{}, err
	}
	return size, time.Unix(secs, 0), nil
}
func (c cliFS) readHead(ctx context.Context, rp string, n int64) ([]byte, error) {
	return sshReadFileHead(c.prof, rp, int(n))
}
func (c cliFS) removeAll(ctx context.Context, rp string) error {
	_, err := runSSH(ctx, c.prof, "rm -rf -- "+remoteShellPath(rp))
	return err
}
func (c cliFS) removeDir(ctx context.Context, rp string) error {
	_, err := runSSH(ctx, c.prof, "rmdir -- "+remoteShellPath(rp))
	return err
}
func (c cliFS) rename(ctx context.Context, oldPath, newPath string) error {
	q := remoteShellPath(newPath)
	_, err := runSSH(ctx, c.prof, "if [ -e "+q+" ] || [ -L "+q+" ]; then echo 'destination already exists' >&2; exit 3; fi; mv -- "+remoteShellPath(oldPath)+" "+q)
	return err
}
func (c cliFS) create(ctx context.Context, rp string, dir bool) error {
	q := remoteShellPath(rp)
	cmd := "mkdir -p -- " + q
	if !dir {
		cmd = "mkdir -p -- " + remoteShellPath(path.Dir(rp)) + " && set -C && : > " + q
	}
	_, err := runSSH(ctx, c.prof, cmd)
	return err
}
func (c cliFS) upload(t remote.Transfer, local, rp string) error {
	return scpTransfer(transferCtx(t), endpoint{path: local}, endpoint{remote: true, prof: c.prof, path: rp})
}
func (c cliFS) download(t remote.Transfer, rp, local string) error {
	return scpTransfer(transferCtx(t), endpoint{remote: true, prof: c.prof, path: rp}, endpoint{path: local})
}

// replace swaps staged in for dst; dst is moved aside first and restored if the swap fails.
func (c cliFS) replace(ctx context.Context, staged, dst string) error {
	q, s := remoteShellPath(dst), remoteShellPath(staged)
	backup := path.Join(path.Dir(dst), "."+path.Base(dst)+".bc-old-"+strconv.FormatInt(time.Now().UnixNano(), 36))
	b := remoteShellPath(backup)
	_, err := runSSH(ctx, c.prof, "mv -- "+q+" "+b+" || exit 1; if mv -- "+s+" "+q+"; then rm -rf -- "+b+" || exit 5; else mv -- "+b+" "+q+"; exit 1; fi")
	if exitCode(err) == swapLeftoverExit {
		return &ops.LeftoverError{Dst: dst, Path: backup, Err: err}
	}
	return err
}
func (c cliFS) serverCopy(ctx context.Context, src, dst string) error {
	_, err := runSSH(ctx, c.prof, "cp -pR -- "+remoteShellPath(src)+" "+remoteShellPath(dst))
	if err != nil {
		return err
	}
	if k, err := c.kind(ctx, dst); err != nil || k == remote.KindNone {
		return fmt.Errorf("server-side copy did not create %s", dst)
	}
	return nil
}
func (c cliFS) treeSize(context.Context, string) int64 { return 0 }
func (c cliFS) resolve(rp string) string               { return rp }

func transferCtx(t remote.Transfer) context.Context {
	if t.Ctx != nil {
		return t.Ctx
	}
	return context.Background()
}

// ---- Interactive authentication -------------------------------------------------------

type authReply struct {
	Answer string
	Err    error
}

// authAskMsg carries a question from a connection attempt to the UI.
type authAskMsg struct {
	Q     remote.Question
	Reply chan authReply
}

func waitAuthEvent(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// prompter returns a remote.Prompter that routes questions through the UI. It is safe to call
// from worker goroutines; it must never be called on the UI goroutine.
func (m model) prompter() remote.Prompter {
	ch := m.authEvents
	if ch == nil {
		return nil
	}
	return func(ctx context.Context, q remote.Question) (string, error) {
		reply := make(chan authReply, 1)
		select {
		case ch <- authAskMsg{Q: q, Reply: reply}:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		select {
		case r := <-reply:
			return r.Answer, r.Err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

// handleAuthAsk shows the next authentication question (one at a time).
func (m *model) handleAuthAsk(msg authAskMsg) tea.Cmd {
	m.authQueue = append(m.authQueue, msg)
	m.showAuthQuestion()
	if !m.authShown {
		m.status = uiText("m_status_question_waiting", nil, "A connection has a question; it opens when this window closes")
	}
	return waitAuthEvent(m.authEvents)
}

// canInterrupt reports whether a question from a background job or connection may open
// now. It must not replace a window the user is working in: what they type would be lost,
// and their next Enter would answer something they have not read.
func (m *model) canInterrupt() bool {
	return !m.helpVisible && (!m.prompts.Active() || m.prompts.Kind == prompt.KindJobs)
}

func (m *model) showAuthQuestion() {
	if len(m.authQueue) == 0 || m.authShown || !m.canInterrupt() {
		return
	}
	if m.prompts.Kind == prompt.KindJobs {
		m.reopenJobCenter = true
	}
	m.authShown = true
	q := m.authQueue[0].Q
	if q.Kind == remote.AskHostKey {
		m.openConfirm(prompt.KindAuth, q.Text, []string{uiText("m_opt_no", nil, "No"), uiText("m_opt_yes", nil, "Yes")}, 0)
		return
	}
	m.openPrompt(prompt.KindAuth, q.Text, "")
	m.promptSecret = q.Secret
}

// answerAuth replies to the pending question; err != nil declines it.
func (m *model) answerAuth(answer string, err error) {
	if len(m.authQueue) == 0 {
		return
	}
	head := m.authQueue[0]
	m.authQueue = m.authQueue[1:]
	head.Reply <- authReply{Answer: answer, Err: err}
	m.promptSecret, m.authShown = false, false
	if m.prompts.Kind == prompt.KindAuth {
		m.prompts.Close()
	}
	m.showQuestions()
}

// showQuestions opens the next waiting question, if any may open now, and brings the job
// center back after the last one.
func (m *model) showQuestions() {
	m.showAuthQuestion()
	m.showNextAsk()
	if m.reopenJobCenter && !m.authShown && m.askingJob == 0 && !m.prompts.Active() {
		m.reopenJobCenter = false
		m.openJobCenter()
	}
}

// ---- Async remote listing ---------------------------------------------------------------

type remoteListedMsg struct {
	PanePath string
	Key      string
	Dir      string
	Entries  []remote.Entry
	Err      error
}

// remoteListCmd lists a remote pane in the background; it may prompt for credentials.
func (m *model) remoteListCmd(panePath string) tea.Cmd {
	c, rp, ok := m.resolveSSHPanePath(panePath)
	if !ok {
		return nil
	}
	pool, ask, key := m.remotePool, m.prompter(), connectionKey(c)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute) // includes time spent answering prompts
		defer cancel()
		fsys, err := openRemoteFS(ctx, pool, c, ask)
		if err != nil {
			return remoteListedMsg{PanePath: panePath, Key: key, Err: err}
		}
		dir, entries, err := fsys.list(ctx, rp)
		return remoteListedMsg{PanePath: panePath, Key: key, Dir: dir, Entries: entries, Err: err}
	}
}

// applyRemoteListing installs a finished listing into whichever pane still shows it.
func (m *model) applyRemoteListing(msg remoteListedMsg) {
	for i := range m.panes {
		p := &m.panes[i]
		if p.Path != msg.PanePath {
			continue
		}
		p.Loading = false
		if msg.Err != nil {
			p.Error = msg.Err.Error()
			p.Entries = nil
			p.Cursor = 0
			m.pruneSelections(p)
			if errors.Is(msg.Err, remote.ErrHostKeyChanged) {
				m.status = msg.Err.Error()
			}
			continue
		}
		p.Error = ""
		keep := ""
		if p.Cursor >= 0 && p.Cursor < len(p.Entries) {
			keep = p.Entries[p.Cursor].Name
		}
		parent := myComputerPath
		if msg.Dir != "/" {
			parent = buildSSHPanePath(msg.Key, path.Dir(msg.Dir))
		}
		entries := make([]fs.Entry, 0, len(msg.Entries))
		for _, e := range msg.Entries {
			if !m.cfg.ShowHidden && strings.HasPrefix(e.Name, ".") {
				continue
			}
			if !m.passesFilters(p, e.Name, e.IsDir) {
				continue
			}
			entries = append(entries, fs.Entry{
				Name: e.Name, Path: buildSSHPanePath(msg.Key, e.Path), IsDir: e.IsDir, IsLink: e.IsLink,
				Size: e.Size, ModTime: e.ModTime, Ext: strings.ToLower(filepath.Ext(e.Name)),
			})
		}
		m.sortListing(entries)
		p.Entries = append([]fs.Entry{{Name: "..", Path: parent, IsDir: true}}, entries...)
		resolved := buildSSHPanePath(msg.Key, msg.Dir)
		if p.Path != resolved {
			p.Path = resolved // "~" resolves to the absolute home folder
		}
		p.Cursor = min(p.Cursor, len(p.Entries)-1)
		for i, e := range p.Entries {
			if e.Name == keep {
				p.Cursor = i
				break
			}
		}
		m.pruneSelections(p)
		selectPending(p)
	}
}

// selectPending moves the cursor to the entry requested before the listing arrived
// (e.g. the folder we just left when going back).
func selectPending(p *pane) {
	if p.SelectPath == "" {
		return
	}
	for i, e := range p.Entries {
		if e.Path == p.SelectPath {
			p.Cursor = i
			break
		}
	}
	p.SelectPath = ""
}

// passesFilters applies the pane and global name/extension filters.
func (m *model) passesFilters(p *pane, name string, isDir bool) bool {
	return matchFilterExpr(name, p.Filter) && matchFilterExpr(name, m.globalFilter) &&
		matchExtFilter(name, isDir, p.ExtFilter) && matchExtFilter(name, isDir, m.globalExtFilter)
}

// localFileName turns a server's file name into one that is possible here: server names may
// hold "\", ".." or ":", which on Windows would lead out of the folder.
func localFileName(name string) string {
	if remote.LocalName(name) {
		return name
	}
	clean := strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	if clean = strings.TrimRight(clean, " ."); !remote.LocalName(clean) {
		clean = "remote_" + clean
	}
	return clean
}

// remoteDownloadTemp downloads a remote file into a private temp folder (for viewing).
func remoteDownloadTemp(ctx context.Context, fsys remoteFS, rp string) (string, error) {
	dir, err := os.MkdirTemp("", "bc-remote-")
	if err != nil {
		return "", err
	}
	name := path.Base(fsys.resolve(rp))
	if name == "" || name == "." || name == "/" {
		name = "remote.tmp"
	}
	name = localFileName(name)
	dst := filepath.Join(dir, name)
	if err := fsys.download(remote.Transfer{Ctx: ctx}, rp, dst); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dst, nil
}
