package app

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arashizadi/bc/internal/ops"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/remote"
)

func TestToolConnKey_RoundTripAndValidation(t *testing.T) {
	for _, c := range []remote.Profile{
		{Type: "docker", Host: "Web_1", User: "app"},
		{Type: "podman", Host: "db"},
		{Type: "kubepod", Host: "api-7d9", Namespace: "prod", Context: "arn:aws:eks:x:cluster/prod", Container: "app"},
		{Type: "rclone", Host: "s3prod"},
	} {
		key := connectionKey(c)
		if strings.Contains(key, "|") {
			t.Fatalf("a key must not contain the path separator: %q", key)
		}
		got, ok := parseToolConnKey(key)
		c.Name = toolConnLabel(c)
		if !ok || got != c {
			t.Fatalf("round trip %+v -> %q -> %+v", c, key, got)
		}
		m := newTestModel(t, t.TempDir(), t.TempDir())
		rc, rp, ok := m.resolveSSHPanePath(buildSSHPanePath(key, "/app/x|y"))
		if !ok || rc != c || rp != "/app/x|y" {
			t.Fatalf("pane path resolves without a saved connection: %+v %q", rc, rp)
		}
	}
	for _, bad := range []remote.Profile{
		{Type: "docker", Host: "-rm"},
		{Type: "docker", Host: ""},
		{Type: "kubepod", Host: "p"},
		{Type: "kubepod", Host: "p", Namespace: "ns", Container: "--privileged"},
		{Type: "rclone", Host: "s3:bucket"},
	} {
		if validateToolProfile(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
		if _, ok := parseToolConnKey(toolConnKey(bad)); ok {
			t.Errorf("decoded an invalid key for %+v", bad)
		}
	}
	if toolPathSpec(remote.Profile{Type: "rclone", Host: "s3"}, "/bucket/a") != "s3:bucket/a" ||
		toolPathSpec(remote.Profile{Type: "kubepod", Host: "p", Namespace: "ns"}, "/x") != "ns/p:/x" {
		t.Fatal("clipboard paths use the tool's own syntax")
	}
}

// fakeContainer serves shell operations from a folder that stands for the container's
// root, so the whole flow runs without docker.
func fakeContainer(t *testing.T) (string, shellRunner) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	local := func(p string) string {
		return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(path.Clean("/"+p), "/")))
	}
	fail := func(code int, msg string) error { return &toolError{code: code, msg: msg} }
	kindOf := func(fi fs.FileInfo) string {
		if fi.IsDir() {
			return "directory"
		}
		return "regular file"
	}
	run := func(ctx context.Context, stdin io.Reader, stdout io.Writer, op shellOp, args ...string) error {
		if stdout == nil {
			stdout = io.Discard
		}
		switch op.name {
		case "home":
			fmt.Fprint(stdout, "/home/app")
		case "list":
			entries, err := os.ReadDir(local(args[0]))
			if err != nil {
				return fail(1, "cd: can't cd to "+args[0])
			}
			fmt.Fprintf(stdout, "%s\nS\n", path.Clean(args[0]))
			for _, e := range entries {
				fi, _ := e.Info()
				fmt.Fprintf(stdout, "%s|%d|%d|%s\n", kindOf(fi), fi.Size(), fi.ModTime().Unix(), e.Name())
			}
		case "stat":
			fi, err := os.Stat(local(args[0]))
			if err != nil {
				return fail(3, "")
			}
			fmt.Fprintf(stdout, "%s|%d|%d\n", kindOf(fi), fi.Size(), fi.ModTime().Unix())
		case "head", "cat":
			f, err := os.Open(local(args[0]))
			if err != nil {
				return fail(1, "cat: "+args[0]+": No such file")
			}
			defer f.Close()
			if op.name == "head" {
				n, _ := strconv.ParseInt(args[1], 10, 64)
				_, err = io.CopyN(stdout, f, n)
				if errors.Is(err, io.EOF) {
					err = nil
				}
				return err
			}
			_, err = io.Copy(stdout, f)
			return err
		case "write":
			f, err := os.Create(local(args[0]))
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(f, stdin)
			return err
		case "rm":
			return os.RemoveAll(local(args[0]))
		case "rmdir":
			return os.Remove(local(args[0]))
		case "mv", "cp":
			if _, err := os.Lstat(local(args[1])); err == nil {
				return fail(4, "destination already exists")
			}
			if op.name == "mv" {
				return os.Rename(local(args[0]), local(args[1]))
			}
			return copyTree(local(args[0]), local(args[1]))
		case "mkdir":
			return os.MkdirAll(local(args[0]), 0o755)
		case "touch":
			if err := os.MkdirAll(filepath.Dir(local(args[0])), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(local(args[0]), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				return fail(1, "file exists")
			}
			return f.Close()
		case "swap":
			b := local(args[1]) + ".old"
			if err := os.Rename(local(args[1]), b); err != nil {
				return err
			}
			if err := os.Rename(local(args[0]), local(args[1])); err != nil {
				return err
			}
			return os.RemoveAll(b)
		case "du":
			s, _ := localDirSize(local(args[0]), time.Now().Add(time.Minute))
			fmt.Fprint(stdout, s.Bytes/1024)
		case "tarout":
			if err := writeTar(stdout, local(args[0]), remote.Transfer{}); err != nil {
				return err
			}
			// Real tar pads the archive to a whole record after its end marker; the
			// reader must take that too, or the command fails writing into a closed pipe.
			_, err := stdout.Write(make([]byte, 10240))
			return err
		case "tarin":
			if err := os.MkdirAll(local(args[0]), 0o755); err != nil {
				return err
			}
			return readTar(stdin, local(args[0]), remote.Transfer{})
		default:
			return fmt.Errorf("fake container: no op %q", op.name)
		}
		return nil
	}
	return root, run
}

func TestContainer_BrowseCopyRenamePreviewDelete(t *testing.T) {
	croot, run := fakeContainer(t)
	prev := containerRunner
	containerRunner = func(c remote.Profile) shellRunner {
		if c.Host != "web" {
			t.Errorf("runner for %q", c.Host)
		}
		return run
	}
	t.Cleanup(func() { containerRunner = prev })
	writeFile(t, filepath.Join(croot, "home", "app", "app.conf"), "port=80\n")
	writeFile(t, filepath.Join(croot, "home", "app", "logs", "a.log"), "line\n")

	local := t.TempDir()
	writeFile(t, filepath.Join(local, "hello.txt"), "hi there")
	writeFile(t, filepath.Join(local, "site", "index.html"), "<h1>x</h1>")
	writeFile(t, filepath.Join(local, "site", "css", "a.css"), "body{}")
	m := newTestModel(t, local, local)
	answer := func(remote.Question) string { return "" }

	m.activePane = 1
	if !m.navigateToSSHProfile(remote.Profile{Type: connDocker, Host: "web"}, true) {
		t.Fatalf("navigate: %s", m.status)
	}
	drive(t, &m, relist(&m), answer)
	if p := m.panes[1]; p.Error != "" || !strings.HasSuffix(p.Path, "|/home/app") || len(p.Entries) < 3 {
		t.Fatalf("listing: path=%q err=%q entries=%v", p.Path, p.Error, names(p.Entries))
	}
	if crumbs := m.breadcrumbs(m.panes[1].Path); crumbs[0].label != "docker:web:" {
		t.Fatalf("crumbs start with the container: %+v", crumbs[0])
	}

	// Upload a file (cat) and a folder (tar).
	m.activePane = 0
	for _, n := range []string{"hello.txt", "site"} {
		cursorTo(t, &m, n)
		m.stageTask(ops.TaskCopy)
	}
	m.executeQueue()
	pumpJob(t, &m, nil)
	if b, _ := os.ReadFile(filepath.Join(croot, "home", "app", "hello.txt")); string(b) != "hi there" {
		t.Fatalf("file upload: %q (%s)", b, m.status)
	}
	if b, _ := os.ReadFile(filepath.Join(croot, "home", "app", "site", "css", "a.css")); string(b) != "body{}" {
		t.Fatalf("folder upload: %q (%s)", b, m.status)
	}

	// Rename and preview in the container.
	m.activePane = 1
	drive(t, &m, relist(&m), answer)
	cursorTo(t, &m, "app.conf")
	m.beginRename()
	m.prompts.Input = "app.old"
	m.pendingCmds = nil
	m.submitPrompt()
	if len(m.pendingCmds) != 1 {
		t.Fatalf("rename should run in the background: %s", m.status)
	}
	drive(t, &m, m.pendingCmds[0], answer)
	if _, err := os.Stat(filepath.Join(croot, "home", "app", "app.old")); err != nil {
		t.Fatalf("rename: %s", m.status)
	}
	drive(t, &m, relist(&m), answer)
	cursorTo(t, &m, "app.old")
	drive(t, &m, m.openRemoteFilePreview(m.panes[1].Entries[m.panes[1].Cursor].Path), answer)
	if !strings.Contains(strings.Join(m.previewLines, "\n"), "port=80") {
		t.Fatalf("preview: %v", m.previewLines)
	}
	m.prompts.Close()

	// Download a folder (tar) and a file (cat), then delete in the container.
	cursorTo(t, &m, "logs")
	m.stageTask(ops.TaskCopy)
	cursorTo(t, &m, "app.old")
	m.stageTask(ops.TaskCopy)
	m.executeQueue()
	pumpJob(t, &m, nil)
	if b, _ := os.ReadFile(filepath.Join(local, "logs", "a.log")); string(b) != "line\n" {
		t.Fatalf("folder download: %q (%s)", b, m.status)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "app.old")); string(b) != "port=80\n" {
		t.Fatalf("file download: %q (%s)", b, m.status)
	}
	drive(t, &m, relist(&m), answer)
	cursorTo(t, &m, "hello.txt")
	m.requestDelete(false)
	m.confirmDelete()
	pumpJob(t, &m, nil)
	if _, err := os.Stat(filepath.Join(croot, "home", "app", "hello.txt")); !os.IsNotExist(err) {
		t.Fatalf("delete in the container: %s", m.status)
	}
	if got := m.clipboardForm(m.panes[1].Path+"/x", false); got != "web:/home/app/x" {
		t.Fatalf("clipboard form %q", got)
	}
}

func TestContainer_MoveWithinContainerUsesServerSide(t *testing.T) {
	croot, run := fakeContainer(t)
	prev := containerRunner
	containerRunner = func(remote.Profile) shellRunner { return run }
	t.Cleanup(func() { containerRunner = prev })
	writeFile(t, filepath.Join(croot, "src", "f.txt"), "data")
	if err := os.MkdirAll(filepath.Join(croot, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}
	key := connectionKey(remote.Profile{Type: connDocker, Host: "web"})
	m := newTestModel(t, t.TempDir(), t.TempDir())
	before := relayed.Load()
	m.startJob("direct", []ops.Task{{ID: "t", Type: ops.TaskMove, Sources: []string{buildSSHPanePath(key, "/src/f.txt")}, Target: buildSSHPanePath(key, "/dst"), ConflictPolicy: ops.ConflictSkip}})
	pumpJob(t, &m, nil)
	if b, _ := os.ReadFile(filepath.Join(croot, "dst", "f.txt")); string(b) != "data" {
		t.Fatalf("move: %s", m.status)
	}
	if _, err := os.Stat(filepath.Join(croot, "src", "f.txt")); !os.IsNotExist(err) {
		t.Fatal("the source is gone after a move")
	}
	if relayed.Load() != before {
		t.Fatal("a move inside one container must not download and upload")
	}
}

func TestReadTar_ConfinesEntries(t *testing.T) {
	outside := t.TempDir()
	for _, hdrs := range [][]*tar.Header{
		{{Name: "../escape.txt", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}},
		{{Name: "/abs.txt", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}},
		{{Name: "link", Typeflag: tar.TypeSymlink, Linkname: outside}, {Name: "link/x.txt", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}},
	} {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for _, h := range hdrs {
			if err := tw.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
			if h.Size > 0 {
				_, _ = tw.Write([]byte("x"))
			}
		}
		_ = tw.Close()
		dir := filepath.Join(t.TempDir(), "in")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = readTar(&buf, dir, remote.Transfer{})
		for _, p := range []string{filepath.Join(filepath.Dir(dir), "escape.txt"), filepath.Join(outside, "x.txt")} {
			if _, err := os.Stat(p); err == nil {
				t.Fatalf("an entry escaped to %s", p)
			}
		}
	}
}

// fakeRclone emulates the rclone commands the backend uses on a local folder per remote.
func fakeRclone(t *testing.T) (string, func(context.Context, io.Reader, io.Writer, io.Writer, ...string) error) {
	t.Helper()
	root := t.TempDir()
	loc := func(spec string) (string, bool) {
		rem, p, ok := strings.Cut(spec, ":")
		if !ok || len(rem) < 2 { // a Windows drive letter is a local path
			return spec, false
		}
		return filepath.Join(root, rem, filepath.FromSlash(p)), true
	}
	type item struct {
		Name    string
		Size    int64
		ModTime time.Time
		IsDir   bool
	}
	itemOf := func(fi fs.FileInfo) item {
		return item{Name: fi.Name(), Size: fi.Size(), ModTime: fi.ModTime(), IsDir: fi.IsDir()}
	}
	exit := func(code int) error { return &toolError{code: code, msg: "exit " + strconv.Itoa(code)} }
	run := func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, args ...string) error {
		var flags []string
		var pos []string
		for i := 1; i < len(args); i++ {
			switch a := args[i]; {
			case a == "--count" || a == "--stats" || a == "--stats-log-level":
				flags = append(flags, a, args[i+1])
				i++
			case strings.HasPrefix(a, "--"):
				flags = append(flags, a)
			default:
				pos = append(pos, a)
			}
		}
		has := func(f string) bool {
			for _, x := range flags {
				if x == f {
					return true
				}
			}
			return false
		}
		p0, _ := loc(pos[0])
		switch args[0] {
		case "lsjson":
			fi, err := os.Stat(p0)
			if err != nil {
				return exit(3)
			}
			if has("--stat") {
				b, _ := json.Marshal(itemOf(fi))
				_, _ = stdout.Write(b)
				return nil
			}
			entries, _ := os.ReadDir(p0)
			var items []item
			for _, e := range entries {
				i, _ := e.Info()
				items = append(items, itemOf(i))
			}
			b, _ := json.Marshal(items)
			_, _ = stdout.Write(b)
		case "cat":
			f, err := os.Open(p0)
			if err != nil {
				return exit(4)
			}
			defer f.Close()
			n, _ := strconv.ParseInt(flags[1], 10, 64)
			_, _ = io.CopyN(stdout, f, n)
		case "copyto", "moveto":
			p1, _ := loc(pos[1])
			if err := os.MkdirAll(filepath.Dir(p1), 0o755); err != nil {
				return err
			}
			fi, err := os.Stat(p0)
			if err != nil {
				return exit(3)
			}
			if args[0] == "moveto" {
				_ = os.RemoveAll(p1)
				return os.Rename(p0, p1)
			}
			if err := copyTree(p0, p1); err != nil {
				return err
			}
			if has("--use-json-log") {
				fmt.Fprintf(stderr, `{"level":"notice","msg":"stats","stats":{"bytes":%d}}`+"\n", fi.Size())
			}
		case "deletefile", "rmdir":
			return os.Remove(p0)
		case "purge":
			return os.RemoveAll(p0)
		case "mkdir":
			return os.MkdirAll(p0, 0o755)
		case "touch":
			return os.WriteFile(p0, nil, 0o644)
		case "size":
			s, _ := localDirSize(p0, time.Now().Add(time.Minute))
			fmt.Fprintf(stdout, `{"count":%d,"bytes":%d}`, s.Files, s.Bytes)
		default:
			return fmt.Errorf("fake rclone: %v", args)
		}
		return nil
	}
	return root, run
}

func TestRcloneFS(t *testing.T) {
	root, run := fakeRclone(t)
	writeFile(t, filepath.Join(root, "s3", "bucket", "a.txt"), "alpha")
	writeFile(t, filepath.Join(root, "s3", "bucket", "dir", "b.txt"), "beta")
	r := rcloneFS{remote: "s3", run: run}
	ctx := context.Background()
	dir, entries, err := r.list(ctx, "/bucket")
	if err != nil || dir != "/bucket" || len(entries) != 2 || entries[0].Path != "/bucket/a.txt" || !entries[1].IsDir {
		t.Fatalf("list %q %+v %v", dir, entries, err)
	}
	if dir, _, _ := r.list(ctx, "~"); dir != "/" {
		t.Fatalf("home is the remote's root, got %q", dir)
	}
	if k, _ := r.kind(ctx, "/bucket/dir"); k != remote.KindDir {
		t.Fatal("kind dir")
	}
	if k, err := r.kind(ctx, "/bucket/nope"); k != remote.KindNone || err != nil {
		t.Fatalf("missing: %v %v", k, err)
	}
	if b, _ := r.readHead(ctx, "/bucket/a.txt", 3); string(b) != "alp" {
		t.Fatalf("head %q", b)
	}
	local := filepath.Join(t.TempDir(), "up.txt")
	writeFile(t, local, "uploaded")
	var progress int64
	tr := remote.Transfer{Ctx: ctx, Progress: func(n int64) { progress += n }}
	if err := r.upload(tr, local, "/bucket/new/up.txt"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "s3", "bucket", "new", "up.txt")); string(b) != "uploaded" || progress != 8 {
		t.Fatalf("upload %q, progress %d", b, progress)
	}
	if err := r.rename(ctx, "/bucket/a.txt", "/bucket/dir/b.txt"); err == nil {
		t.Fatal("rename must not replace an existing object")
	}
	if err := r.rename(ctx, "/bucket/a.txt", "/bucket/c.txt"); err != nil {
		t.Fatal(err)
	}
	if err := r.removeAll(ctx, "/bucket/dir"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "s3", "bucket", "dir")); !os.IsNotExist(err) {
		t.Fatal("purge")
	}
	if err := r.removeAll(ctx, "/"); err == nil {
		t.Fatal("the whole remote is never removed")
	}
	if r.treeSize(context.Background(), "/bucket") != int64(len("uploaded")+len("alpha")) {
		t.Fatalf("size %d", r.treeSize(context.Background(), "/bucket"))
	}
}

func TestToolPicker_OpensChosenContainer(t *testing.T) {
	prev := toolDiscover
	toolDiscover = func(kind string) ([]toolTarget, error) {
		return []toolTarget{{Label: "web   nginx · Up", Profile: remote.Profile{Type: kind, Host: "web"}}}, nil
	}
	t.Cleanup(func() { toolDiscover = prev })
	m := newTestModel(t, t.TempDir(), t.TempDir())
	cmd := m.openToolPicker(connDocker)
	next, _ := m.Update(cmd())
	m = next.(model)
	if m.prompts.Kind != prompt.KindPick || len(m.pick.items) != 1 {
		t.Fatalf("pick list: %q", m.prompts.Kind)
	}
	m.submitConfirmPrompt()
	if c, rp, ok := m.resolveSSHPanePath(m.active().Path); !ok || c.Host != "web" || rp != "~" {
		t.Fatalf("pane %q", m.active().Path)
	}
}

func TestKubePod_EnterOpensFilesShiftEnterDescribes(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	pod := kubeLoc{Context: "ctx/a", Namespace: "prod", Deployment: "api", Pod: "api-1"}.path()
	m.kubeItems = map[string]kubeItem{pod: {Containers: []string{"app", "sidecar"}}}
	m.openPodFiles(pod)
	if m.prompts.Kind != prompt.KindPick {
		t.Fatal("several containers: pick one")
	}
	m.prompts.Selected = 1
	m.submitConfirmPrompt()
	c, _, ok := m.resolveSSHPanePath(m.active().Path)
	if !ok || c.Type != connPod || c.Container != "sidecar" || c.Context != "ctx/a" || c.Namespace != "prod" {
		t.Fatalf("pod files: %+v (%q)", c, m.active().Path)
	}
	m.kubeItems[pod] = kubeItem{Containers: []string{"only"}}
	m.openPodFiles(pod)
	if c, _, _ := m.resolveSSHPanePath(m.active().Path); c.Container != "only" {
		t.Fatal("one container opens directly")
	}
}

// copyTree copies a file or folder (test helper for the fakes).
func copyTree(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	}
	return os.CopyFS(dst, os.DirFS(src))
}

func TestToolErrorLine_PicksTheCause(t *testing.T) {
	for in, want := range map[string]string{
		"sh: 1: cd: can't cd to /nope\ncommand terminated with exit code 1\n":                                                                          "sh: 1: cd: can't cd to /nope",
		"tar: ./private: Cannot open: Permission denied\ntar: Exiting with failure status due to previous errors\ncommand terminated with exit code 2": "tar: ./private: Cannot open: Permission denied",
		"Defaulted container \"app\" out of: app, sidecar\nerror: unable to upgrade connection: container not found (\"app\")":                         "error: unable to upgrade connection: container not found (\"app\")",
		"command terminated with exit code 137\n": "command terminated with exit code 137",
		"": "",
	} {
		if got := toolErrorLine(in); got != want {
			t.Errorf("toolErrorLine(%q) = %q, want %q", in, got, want)
		}
	}
}
