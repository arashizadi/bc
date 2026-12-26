package app

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/remote"
	"github.com/arashizadi/bc/internal/safeexec"
)

// Connections served by another program's command line: Docker and Podman containers
// (docker/podman exec), files inside Kubernetes pods (kubectl exec) and cloud storage
// through rclone (S3, GCS, Azure Blob, Drive and the rest). They are connection types,
// so panes, previews, copy/move, delete, rename and new folder work on them as on an SSH
// host.
//
// Containers and pods are reached through a POSIX shell inside them: every operation is
// one "sh -c" script whose paths arrive as arguments ("$1"), never spliced into the
// script. Single files stream through cat (with progress); folders stream as tar, read
// here with every entry confined to the destination folder. The container needs sh, cat
// and tar (busybox is enough); stat gives sizes and times when present.

const (
	connDocker = "docker"
	connPodman = "podman"
	connPod    = "kubepod"
	connRclone = "rclone"
)

// isToolConn reports a connection served by a CLI tool rather than SSH.
func isToolConn(c remote.Profile) bool {
	switch strings.ToLower(c.Type) {
	case connDocker, connPodman, connPod, connRclone:
		return true
	}
	return false
}

// toolConnKey identifies a tool connection. Unlike SSH keys it keeps case (container
// names are case-sensitive) and can be decoded again, so a pane path alone is enough to
// reach the connection (after a restart, or in a background job).
func toolConnKey(c remote.Profile) string {
	parts := []string{strings.ToLower(c.Type), c.Host, c.User, c.Context, c.Namespace, c.Container}
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "tool:" + strings.Join(parts, ",")
}

// parseToolConnKey decodes toolConnKey.
func parseToolConnKey(key string) (remote.Profile, bool) {
	raw, ok := strings.CutPrefix(key, "tool:")
	if !ok {
		return remote.Profile{}, false
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 6 {
		return remote.Profile{}, false
	}
	for i, p := range parts {
		u, err := url.PathUnescape(p)
		if err != nil {
			return remote.Profile{}, false
		}
		parts[i] = u
	}
	c := remote.Profile{Type: parts[0], Host: parts[1], User: parts[2], Context: parts[3], Namespace: parts[4], Container: parts[5]}
	c.Name = toolConnLabel(c)
	if !isToolConn(c) || validateToolProfile(c) != nil {
		return remote.Profile{}, false
	}
	return c, true
}

// toolConnLabel names a tool connection for titles and crumbs.
func toolConnLabel(c remote.Profile) string {
	switch strings.ToLower(c.Type) {
	case connPod:
		s := "pod:" + c.Namespace + "/" + c.Host
		if c.Container != "" {
			s += "[" + c.Container + "]"
		}
		return s
	case connRclone:
		return "rclone:" + c.Host
	}
	return strings.ToLower(c.Type) + ":" + c.Host
}

// toolPathSpec is how the tool itself writes a location (docker cp, kubectl cp and rclone
// syntax), for the clipboard.
func toolPathSpec(c remote.Profile, rp string) string {
	switch strings.ToLower(c.Type) {
	case connPod:
		return c.Namespace + "/" + c.Host + ":" + rp
	case connRclone:
		return c.Host + ":" + strings.TrimPrefix(rp, "/")
	}
	return c.Host + ":" + rp
}

// validateToolProfile refuses values a CLI would read as options, or that cannot name
// anything.
func validateToolProfile(c remote.Profile) error {
	if strings.TrimSpace(c.Host) == "" {
		return errors.New(uiText("m_err_tool_target_required", nil, "a container, pod or remote name is required"))
	}
	for _, v := range []string{c.Host, c.User, c.Context, c.Namespace, c.Container} {
		if strings.HasPrefix(v, "-") || strings.ContainsAny(v, "\x00\n\r") {
			return errors.New(uiText("m_err_tool_value_invalid", nil, "names must not start with '-' or contain line breaks"))
		}
	}
	if strings.ToLower(c.Type) == connPod && c.Namespace == "" {
		return errors.New(uiText("m_err_tool_namespace_required", nil, "a pod needs its namespace"))
	}
	if strings.ToLower(c.Type) == connRclone && strings.ContainsAny(c.Host, ":/") {
		return errors.New(uiText("m_err_rclone_remote_invalid", nil, "an rclone remote name has no ':' or '/'"))
	}
	return nil
}

// openToolFS returns the backend for a tool connection.
func openToolFS(c remote.Profile) (remoteFS, error) {
	if err := validateToolProfile(c); err != nil {
		return nil, err
	}
	switch strings.ToLower(c.Type) {
	case connDocker, connPodman:
		return &shellFS{label: toolConnLabel(c), run: containerRunner(c)}, nil
	case connPod:
		return &shellFS{label: toolConnLabel(c), run: podRunner(c)}, nil
	case connRclone:
		return rcloneFS{remote: c.Host, run: rcloneRunner}, nil
	}
	return nil, fmt.Errorf("unknown connection type %q", c.Type)
}

// runTool runs a CLI with optional stdin/stdout; a failure carries the line that explains
// it (see toolErrorLine).
func runTool(ctx context.Context, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	bin, err := lookTool(name)
	if err != nil {
		return fmt.Errorf("%s not found (install it or set tools.%s)", name, name)
	}
	cmd := safeexec.CommandContext(ctx, bin, args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, n: 16 << 10}
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if msg := toolErrorLine(stderr.String()); msg != "" {
			return &toolError{code: exitCodeOf(err), msg: safeLine(msg)}
		}
		return &toolError{code: exitCodeOf(err), msg: err.Error()}
	}
	return nil
}

// toolErrorLine picks the line of a failed command's error output that explains it: the
// first one that is not a routine notice. kubectl ends with "command terminated with exit
// code N" and tar with "Exiting with failure status due to previous errors"; the cause
// ("can't cd to ...", "Cannot open: Permission denied") comes before them.
func toolErrorLine(s string) string {
	var lines []string
	for l := range strings.Lines(s) {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "command terminated with exit code"),
			strings.HasPrefix(l, "Defaulted container"),
			strings.HasPrefix(l, "Unable to use a TTY"),
			strings.Contains(l, "Exiting with failure status due to previous errors"),
			strings.Contains(l, "Removing leading"):
			continue
		}
		return l
	}
	if len(lines) > 0 {
		return lines[len(lines)-1]
	}
	return ""
}

// toolError is a failed CLI call: its exit code and last error line.
type toolError struct {
	code int
	msg  string
}

func (e *toolError) Error() string { return e.msg }

func toolExitCode(err error) int {
	if te, ok := errors.AsType[*toolError](err); ok {
		return te.code
	}
	return -1
}

// Shell backends (containers and pods).

// shellOp is a script run with "sh -c"; name lets tests stand in for a container.
type shellOp struct{ name, script string }

var (
	opHome = shellOp{"home", `printf '%s' "${HOME:-/}"`}
	opList = shellOp{"list", `cd -- "$1" || exit 1; pwd; if command -v stat >/dev/null 2>&1; then echo S; stat -L -c '%F|%s|%Y|%n' -- * .[!.]* ..?* 2>/dev/null; else echo L; LC_ALL=C ls -1Ap; fi; exit 0`}
	// A final link counts as itself, unless $2 asks to follow it.
	opStat   = shellOp{"stat", `[ -e "$1" ] || [ -L "$1" ] || exit 3; if [ -L "$1" ] && [ -z "$2" ]; then echo 'link|0|0'; exit 0; fi; stat -L -c '%F|%s|%Y' -- "$1" 2>/dev/null || { if [ -d "$1" ]; then echo 'directory|0|0'; else echo 'file|0|0'; fi; }`}
	opHead   = shellOp{"head", `head -c "$2" -- "$1"`}
	opCat    = shellOp{"cat", `cat -- "$1"`}
	opWrite  = shellOp{"write", `cat > "$1"`}
	opRm     = shellOp{"rm", `rm -rf -- "$1"`}
	opRmdir  = shellOp{"rmdir", `rmdir -- "$1"`}
	opMv     = shellOp{"mv", `if [ -e "$2" ] || [ -L "$2" ]; then echo 'destination already exists' >&2; exit 4; fi; mv -- "$1" "$2"`}
	opMkdir  = shellOp{"mkdir", `mkdir -p -- "$1"`}
	opTouch  = shellOp{"touch", `mkdir -p -- "$(dirname "$1")" && set -C && : > "$1"`}
	opCp     = shellOp{"cp", `if [ -e "$2" ] || [ -L "$2" ]; then echo 'destination already exists' >&2; exit 4; fi; cp -pR -- "$1" "$2"`}
	opSwap   = shellOp{"swap", `b="$2.bc-old-$$"; mv -- "$2" "$b" || exit 1; if mv -- "$1" "$2"; then rm -rf -- "$b" || exit 5; else mv -- "$b" "$2"; exit 1; fi`}
	opDu     = shellOp{"du", `du -sk -- "$1" 2>/dev/null | cut -f1`}
	opTarOut = shellOp{"tarout", `cd -- "$1" && tar -cf - .`}
	opTarIn  = shellOp{"tarin", `mkdir -p -- "$1" && cd -- "$1" && tar -x -o -f -`}
)

// shellRunner runs op inside a container or pod with args as $1, $2, ...
type shellRunner func(ctx context.Context, stdin io.Reader, stdout io.Writer, op shellOp, args ...string) error

// containerRunner and podRunner build runners; tests replace them with fakes.
var (
	containerRunner = func(c remote.Profile) shellRunner {
		engine := strings.ToLower(c.Type)
		return func(ctx context.Context, stdin io.Reader, stdout io.Writer, op shellOp, args ...string) error {
			argv := []string{"exec"}
			if stdin != nil {
				argv = append(argv, "-i")
			}
			if c.User != "" {
				argv = append(argv, "-u", c.User)
			}
			argv = append(argv, c.Host, "sh", "-c", op.script, "sh")
			return runTool(ctx, stdin, stdout, engine, append(argv, args...)...)
		}
	}
	podRunner = func(c remote.Profile) shellRunner {
		return func(ctx context.Context, stdin io.Reader, stdout io.Writer, op shellOp, args ...string) error {
			var argv []string
			if c.Context != "" {
				argv = append(argv, "--context", c.Context)
			}
			argv = append(argv, "exec")
			if stdin != nil {
				argv = append(argv, "-i")
			}
			argv = append(argv, "-n", c.Namespace, c.Host)
			if c.Container != "" {
				argv = append(argv, "-c", c.Container)
			}
			argv = append(argv, "--", "sh", "-c", op.script, "sh")
			return runTool(ctx, stdin, stdout, "kubectl", append(argv, args...)...)
		}
	}
)

// shellFS is a remoteFS on top of a shell in a container or pod.
type shellFS struct {
	label string
	run   shellRunner

	homeOnce sync.Once
	home     string
}

func (s *shellFS) out(ctx context.Context, op shellOp, args ...string) (string, error) {
	var b bytes.Buffer
	err := s.run(ctx, nil, &b, op, args...)
	return b.String(), err
}

// abs expands a leading "~" to the shell user's home folder.
func (s *shellFS) abs(ctx context.Context, rp string) string {
	if rp != "~" && !strings.HasPrefix(rp, "~/") {
		if rp == "" {
			return "/"
		}
		return rp
	}
	s.homeOnce.Do(func() {
		h, err := s.out(ctx, opHome)
		s.home = strings.TrimSpace(h)
		if err != nil || !strings.HasPrefix(s.home, "/") {
			s.home = "/"
		}
	})
	return path.Join(s.home, strings.TrimPrefix(rp, "~"))
}

func (s *shellFS) resolve(rp string) string { return s.abs(context.Background(), rp) }

func (s *shellFS) list(ctx context.Context, rp string) (string, []remote.Entry, error) {
	rp = s.abs(ctx, rp)
	out, err := s.out(ctx, opList, rp)
	if err != nil {
		if strings.Contains(err.Error(), "executable file not found") || strings.Contains(err.Error(), "\"sh\"") {
			return rp, nil, fmt.Errorf("%s has no shell (sh), so its files cannot be listed: %w", s.label, err)
		}
		return rp, nil, err
	}
	lines := strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n")
	if len(lines) < 2 {
		return rp, nil, fmt.Errorf("unexpected listing from %s", s.label)
	}
	dir := strings.TrimSpace(lines[0])
	if !strings.HasPrefix(dir, "/") {
		dir = rp
	}
	var entries []remote.Entry
	switch strings.TrimSpace(lines[1]) {
	case "S":
		for _, l := range lines[2:] {
			kind, rest, ok := strings.Cut(l, "|")
			if !ok {
				continue
			}
			size, rest, _ := strings.Cut(rest, "|")
			mtime, name, ok := strings.Cut(rest, "|")
			if !ok || name == "" || name == "." || name == ".." {
				continue
			}
			e := remote.Entry{Name: name, Path: path.Join(dir, name), IsDir: kind == "directory"}
			e.Size, _ = strconv.ParseInt(size, 10, 64)
			if sec, err := strconv.ParseInt(mtime, 10, 64); err == nil && sec > 0 {
				e.ModTime = time.Unix(sec, 0)
			}
			entries = append(entries, e)
		}
	default:
		for _, l := range lines[2:] {
			l = strings.TrimRight(l, "\r")
			name := strings.TrimSuffix(l, "/")
			if name == "" || name == "." || name == ".." {
				continue
			}
			entries = append(entries, remote.Entry{Name: name, Path: path.Join(dir, name), IsDir: strings.HasSuffix(l, "/")})
		}
	}
	return dir, entries, nil
}

func (s *shellFS) statLine(ctx context.Context, rp string, follow bool) (remote.EntryKind, int64, time.Time, error) {
	mode := ""
	if follow {
		mode = "follow"
	}
	out, err := s.out(ctx, opStat, s.abs(ctx, rp), mode)
	if err != nil {
		if toolExitCode(err) == 3 {
			return remote.KindNone, 0, time.Time{}, nil
		}
		return remote.KindNone, 0, time.Time{}, err
	}
	kind, rest, _ := strings.Cut(strings.TrimSpace(out), "|")
	size, mtime, _ := strings.Cut(rest, "|")
	n, _ := strconv.ParseInt(size, 10, 64)
	var mod time.Time
	if sec, err := strconv.ParseInt(mtime, 10, 64); err == nil && sec > 0 {
		mod = time.Unix(sec, 0)
	}
	if kind == "directory" {
		return remote.KindDir, n, mod, nil
	}
	return remote.KindFile, n, mod, nil
}

func (s *shellFS) exists(ctx context.Context, rp string) (bool, error) {
	k, _, _, err := s.statLine(ctx, rp, false)
	return k != remote.KindNone, err
}

func (s *shellFS) kind(ctx context.Context, rp string) (remote.EntryKind, error) {
	k, _, _, err := s.statLine(ctx, rp, false)
	return k, err
}

func (s *shellFS) stat(ctx context.Context, rp string) (int64, time.Time, error) {
	k, n, mod, err := s.statLine(ctx, rp, true)
	if err == nil && k == remote.KindNone {
		err = fs.ErrNotExist
	}
	return n, mod, err
}

func (s *shellFS) readHead(ctx context.Context, rp string, n int64) ([]byte, error) {
	var b bytes.Buffer
	err := s.run(ctx, nil, &limitedWriter{w: &b, n: int(n)}, opHead, s.abs(ctx, rp), strconv.FormatInt(n, 10))
	return b.Bytes(), err
}

func (s *shellFS) removeAll(ctx context.Context, rp string) error {
	rp = s.abs(ctx, rp)
	if rp == "/" || rp == "" {
		return errors.New("refusing to remove the root folder")
	}
	_, err := s.out(ctx, opRm, rp)
	return err
}

func (s *shellFS) removeDir(ctx context.Context, rp string) error {
	_, err := s.out(ctx, opRmdir, s.abs(ctx, rp))
	return err
}

func (s *shellFS) rename(ctx context.Context, oldPath, newPath string) error {
	_, err := s.out(ctx, opMv, s.abs(ctx, oldPath), s.abs(ctx, newPath))
	return err
}

func (s *shellFS) create(ctx context.Context, rp string, dir bool) error {
	op := opTouch
	if dir {
		op = opMkdir
	}
	_, err := s.out(ctx, op, s.abs(ctx, rp))
	return err
}

func (s *shellFS) replace(ctx context.Context, staged, dst string) error {
	_, err := s.out(ctx, opSwap, s.abs(ctx, staged), s.abs(ctx, dst))
	if toolExitCode(err) == swapLeftoverExit {
		return &ops.LeftoverError{Dst: dst, Path: dst + ".bc-old-*", Err: err}
	}
	return err
}

func (s *shellFS) serverCopy(ctx context.Context, src, dst string) error {
	_, err := s.out(ctx, opCp, s.abs(ctx, src), s.abs(ctx, dst))
	return err
}

func (s *shellFS) treeSize(ctx context.Context, rp string) int64 {
	ctx, cancel := context.WithTimeout(ctx, dirSizeTimeout)
	defer cancel()
	out, err := s.out(ctx, opDu, s.abs(ctx, rp))
	if err != nil {
		return 0
	}
	kb, _ := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	return kb * 1024
}

// upload copies a local file or folder to the exact path rp.
func (s *shellFS) upload(t remote.Transfer, local, rp string) error {
	ctx := transferCtx(t)
	rp = s.abs(ctx, rp)
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		f, err := os.Open(local)
		if err != nil {
			return err
		}
		defer f.Close()
		return s.run(ctx, &xferReader{r: f, t: t}, nil, opWrite, rp)
	}
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(writeTar(pw, local, t)) }()
	err = s.run(ctx, pr, nil, opTarIn, rp)
	pr.CloseWithError(err)
	return err
}

// download copies the file or folder rp to the exact local path local.
func (s *shellFS) download(t remote.Transfer, rp, local string) error {
	ctx := transferCtx(t)
	k, _, _, err := s.statLine(ctx, rp, true)
	if err != nil {
		return err
	}
	if k == remote.KindNone {
		return fs.ErrNotExist
	}
	if k != remote.KindDir {
		f, err := os.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		err = s.run(ctx, nil, &xferWriter{w: f, t: t}, opCat, s.abs(ctx, rp))
		if err == nil && t.Sync {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(local)
		}
		return err
	}
	if err := os.Mkdir(local, 0o755); err != nil {
		return err
	}
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := readTar(pr, local, t)
		if err == nil {
			// tar pads the archive past its end marker (to a whole record); read the rest
			// so the command can finish writing instead of failing on a closed pipe.
			_, err = io.Copy(io.Discard, pr)
		}
		pr.CloseWithError(err)
		done <- err
	}()
	err = s.run(ctx, nil, pw, opTarOut, s.abs(ctx, rp))
	pw.CloseWithError(err)
	if terr := <-done; terr != nil {
		err = terr // the reader's own error (e.g. an unsafe name) says more than the pipe's
	}
	if err != nil {
		_ = os.RemoveAll(local)
	}
	return err
}

// xferReader reports progress and honors pause/cancel while a transfer reads.
type xferReader struct {
	r io.Reader
	t remote.Transfer
}

func (x *xferReader) Read(p []byte) (int, error) {
	if err := x.t.Check(); err != nil {
		return 0, err
	}
	n, err := x.r.Read(p)
	if n > 0 && x.t.Progress != nil {
		x.t.Progress(int64(n))
	}
	return n, err
}

// xferWriter is the writing counterpart of xferReader.
type xferWriter struct {
	w io.Writer
	t remote.Transfer
}

func (x *xferWriter) Write(p []byte) (int, error) {
	if err := x.t.Check(); err != nil {
		return 0, err
	}
	n, err := x.w.Write(p)
	if n > 0 && x.t.Progress != nil {
		x.t.Progress(int64(n))
	}
	return n, err
}

// writeTar streams a local folder's contents as tar. Links are stored as links, never
// followed.
func writeTar(w io.Writer, root string, t remote.Transfer) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		}
		hdr, err := tar.FileInfoHeader(info, filepath.ToSlash(link))
		if err != nil {
			t.Skip(p, remote.SkipSpecial)
			return nil
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, &xferReader{r: f, t: t})
		return err
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// readTar extracts a tar stream into dir. Every entry is confined to dir (os.Root): a
// name with "..", an absolute name, or a link pointing outside cannot escape it.
func readTar(r io.Reader, dir string, t remote.Transfer) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(bufio.NewReaderSize(r, 256<<10))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if name == "." || name == "" {
			continue
		}
		if !fs.ValidPath(name) {
			return fmt.Errorf("refusing unsafe name in the transfer: %q", hdr.Name)
		}
		if slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool { return !remote.LocalName(part) }) {
			t.Skip(name, remote.SkipBadName)
			continue
		}
		local := filepath.FromSlash(name)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(local, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if parent := filepath.Dir(local); parent != "." {
				if err := root.MkdirAll(parent, 0o755); err != nil {
					return err
				}
			}
			f, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fs.FileMode(hdr.Mode)&0o777|0o600)
			if errors.Is(err, fs.ErrExist) {
				t.Skip(name, remote.SkipSameName) // "Readme" next to "README"
				continue
			}
			if err != nil {
				return err
			}
			_, err = io.Copy(&xferWriter{w: f, t: t}, tr)
			if err == nil && t.Sync {
				err = f.Sync()
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if !hdr.ModTime.IsZero() {
				_ = root.Chtimes(local, hdr.ModTime, hdr.ModTime)
			}
		case tar.TypeSymlink:
			// Recreated when the system allows it; os.Root keeps it from being used to
			// write outside dir. Failures (e.g. Windows without the privilege) skip it.
			if err := root.Symlink(hdr.Linkname, local); err != nil {
				t.Skip(name, "a link, which could not be made here")
			}
		case tar.TypeLink:
			// Another name of a file that came before: copy it, which needs no link support.
			if err := copyInRoot(root, filepath.FromSlash(path.Clean(hdr.Linkname)), local, t); errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrExist) {
				t.Skip(name, remote.SkipDangling)
			} else if err != nil {
				return err
			}
		default:
			t.Skip(name, remote.SkipSpecial)
		}
	}
}

// copyInRoot copies the file from to the new file to, both inside root.
func copyInRoot(root *os.Root, from, to string, t remote.Transfer) error {
	in, err := root.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if parent := filepath.Dir(to); parent != "." {
		if err := root.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(&xferWriter{w: out, t: t}, in)
	if err == nil && t.Sync {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		_ = root.Chtimes(to, info.ModTime(), info.ModTime())
	}
	return err
}

// rclone.

// rcloneRunner runs rclone; tests replace it.
var rcloneRunner = func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, args ...string) error {
	bin, err := lookTool("rclone")
	if err != nil {
		return errors.New("rclone not found (install it or set tools.rclone)")
	}
	cmd := safeexec.CommandContext(ctx, bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.WaitDelay = 3 * time.Second
	return cmd.Run()
}

// rcloneFS is a remoteFS on an rclone remote. Pane paths start with "/" ("/bucket/dir");
// rclone sees "remote:bucket/dir".
type rcloneFS struct {
	remote string
	run    func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, args ...string) error
}

func (r rcloneFS) spec(rp string) string {
	if rp == "~" || strings.HasPrefix(rp, "~/") {
		rp = strings.TrimPrefix(rp, "~")
	}
	return r.remote + ":" + strings.TrimPrefix(path.Clean("/"+rp), "/")
}

func (r rcloneFS) resolve(rp string) string {
	return "/" + strings.TrimPrefix(r.spec(rp), r.remote+":")
}

// call runs rclone and returns stdout; a failure carries rclone's last error line and its
// exit code (3: folder not found, 4: file not found).
func (r rcloneFS) call(ctx context.Context, args ...string) ([]byte, error) {
	var out bytes.Buffer
	var stderr bytes.Buffer
	err := r.run(ctx, nil, &out, &limitedWriter{w: &stderr, n: 16 << 10}, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		code := exitCodeOf(err)
		if te, ok := errors.AsType[*toolError](err); ok {
			code = te.code
		}
		return nil, &toolError{code: code, msg: safeLine(lastLine(msg))}
	}
	return out.Bytes(), nil
}

type rcloneItem struct {
	Name    string    `json:"Name"`
	Size    int64     `json:"Size"`
	ModTime time.Time `json:"ModTime"`
	IsDir   bool      `json:"IsDir"`
}

func (r rcloneFS) list(ctx context.Context, rp string) (string, []remote.Entry, error) {
	dir := r.resolve(rp)
	out, err := r.call(ctx, "lsjson", r.spec(rp))
	if err != nil {
		return dir, nil, err
	}
	var items []rcloneItem
	if err := json.Unmarshal(out, &items); err != nil {
		return dir, nil, fmt.Errorf("rclone lsjson: %w", err)
	}
	entries := make([]remote.Entry, 0, len(items))
	for _, it := range items {
		if it.Name == "" || strings.ContainsAny(it.Name, "/") {
			continue
		}
		entries = append(entries, remote.Entry{Name: it.Name, Path: path.Join(dir, it.Name), IsDir: it.IsDir, Size: it.Size, ModTime: it.ModTime})
	}
	return dir, entries, nil
}

func (r rcloneFS) statItem(ctx context.Context, rp string) (rcloneItem, bool, error) {
	if r.resolve(rp) == "/" {
		return rcloneItem{IsDir: true}, true, nil
	}
	out, err := r.call(ctx, "lsjson", "--stat", r.spec(rp))
	if err != nil {
		if c := toolExitCode(err); c == 3 || c == 4 {
			return rcloneItem{}, false, nil
		}
		return rcloneItem{}, false, err
	}
	var it rcloneItem
	if err := json.Unmarshal(out, &it); err != nil {
		return rcloneItem{}, false, err
	}
	return it, true, nil
}

func (r rcloneFS) exists(ctx context.Context, rp string) (bool, error) {
	_, ok, err := r.statItem(ctx, rp)
	return ok, err
}

func (r rcloneFS) kind(ctx context.Context, rp string) (remote.EntryKind, error) {
	it, ok, err := r.statItem(ctx, rp)
	switch {
	case err != nil || !ok:
		return remote.KindNone, err
	case it.IsDir:
		return remote.KindDir, nil
	}
	return remote.KindFile, nil
}

func (r rcloneFS) stat(ctx context.Context, rp string) (int64, time.Time, error) {
	it, ok, err := r.statItem(ctx, rp)
	if err == nil && !ok {
		err = fs.ErrNotExist
	}
	return it.Size, it.ModTime, err
}

func (r rcloneFS) readHead(ctx context.Context, rp string, n int64) ([]byte, error) {
	return r.call(ctx, "cat", "--count", strconv.FormatInt(n, 10), r.spec(rp))
}

func (r rcloneFS) removeAll(ctx context.Context, rp string) error {
	if r.resolve(rp) == "/" {
		return errors.New("refusing to remove the whole remote")
	}
	k, err := r.kind(ctx, rp)
	switch {
	case err != nil:
		return err
	case k == remote.KindNone:
		return nil
	case k == remote.KindDir:
		_, err = r.call(ctx, "purge", r.spec(rp))
	default:
		_, err = r.call(ctx, "deletefile", r.spec(rp))
	}
	return err
}

func (r rcloneFS) removeDir(ctx context.Context, rp string) error {
	_, err := r.call(ctx, "rmdir", r.spec(rp))
	return err
}

func (r rcloneFS) rename(ctx context.Context, oldPath, newPath string) error {
	if ok, err := r.exists(ctx, newPath); err != nil || ok {
		if err == nil {
			err = errors.New("destination already exists")
		}
		return err
	}
	_, err := r.call(ctx, "moveto", r.spec(oldPath), r.spec(newPath))
	return err
}

func (r rcloneFS) create(ctx context.Context, rp string, dir bool) error {
	if ok, err := r.exists(ctx, rp); err != nil || ok {
		if err == nil {
			err = errors.New("already exists")
		}
		return err
	}
	if dir {
		_, err := r.call(ctx, "mkdir", r.spec(rp))
		return err
	}
	_, err := r.call(ctx, "touch", r.spec(rp))
	return err
}

func (r rcloneFS) replace(ctx context.Context, staged, dst string) error {
	_, err := r.call(ctx, "moveto", r.spec(staged), r.spec(dst))
	return err
}

func (r rcloneFS) serverCopy(ctx context.Context, src, dst string) error {
	if ok, err := r.exists(ctx, dst); err != nil || ok {
		if err == nil {
			err = errors.New("destination already exists")
		}
		return err
	}
	_, err := r.call(ctx, "copyto", r.spec(src), r.spec(dst))
	return err
}

func (r rcloneFS) treeSize(ctx context.Context, rp string) int64 {
	ctx, cancel := context.WithTimeout(ctx, dirSizeTimeout)
	defer cancel()
	out, err := r.call(ctx, "size", "--json", r.spec(rp))
	if err != nil {
		return 0
	}
	var s struct {
		Bytes int64 `json:"bytes"`
	}
	_ = json.Unmarshal(out, &s)
	return s.Bytes
}

func (r rcloneFS) upload(t remote.Transfer, local, rp string) error {
	return r.copyWithProgress(t, local, r.spec(rp))
}

func (r rcloneFS) download(t remote.Transfer, rp, local string) error {
	return r.copyWithProgress(t, r.spec(rp), local)
}

// copyWithProgress runs "rclone copyto" and turns its JSON stats into progress. Pause
// waits between stats reports (rclone stalls once its log pipe is full).
func (r rcloneFS) copyWithProgress(t remote.Transfer, from, to string) error {
	ctx := transferCtx(t)
	pr, pw := io.Pipe()
	var last int64
	var errLine string
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			var rec struct {
				Level  string `json:"level"`
				Msg    string `json:"msg"`
				Object string `json:"object"`
				Stats  *struct {
					Bytes int64 `json:"bytes"`
				} `json:"stats"`
			}
			if json.Unmarshal(sc.Bytes(), &rec) != nil {
				continue
			}
			if rec.Level == "error" && rec.Msg != "" {
				errLine = rec.Msg
			}
			// rclone leaves links and special files out with only a notice.
			if strings.Contains(rec.Msg, "Can't follow symlink") || strings.Contains(rec.Msg, "Can't copy") || strings.Contains(rec.Msg, "Can't transfer non file") {
				t.Skip(rec.Object, "rclone leaves links and special files out")
			}
			if rec.Stats != nil && rec.Stats.Bytes > last {
				if t.Progress != nil {
					t.Progress(rec.Stats.Bytes - last)
				}
				last = rec.Stats.Bytes
				_ = t.Check()
			}
		}
		_, _ = io.Copy(io.Discard, pr)
	}()
	err := r.run(ctx, nil, io.Discard, pw, "copyto", "--create-empty-src-dirs", "--use-json-log", "--stats", "500ms", "--stats-log-level", "NOTICE", from, to)
	pw.Close()
	<-done
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errLine != "" {
			return errors.New(safeLine(errLine))
		}
		return err
	}
	return nil
}
