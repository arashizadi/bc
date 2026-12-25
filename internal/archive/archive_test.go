package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(files[n]))
	}
	zw.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeTGZ(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for n, c := range files {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(c)), Typeflag: tar.TypeReg})
		tw.Write([]byte(c))
	}
	tw.Close()
	gz.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(es []Entry) []string {
	var out []string
	for _, e := range es {
		n := e.Name
		if e.IsDir {
			n += "/"
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func TestListAndRead_ZipAndTarGz(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"readme.md": "# hi", "src/main.go": "package main", "src/lib/util.go": "package lib"}
	for _, name := range []string{"a.zip", "a.tar.gz"} {
		p := filepath.Join(dir, name)
		if strings.HasSuffix(name, ".zip") {
			writeZip(t, p, files)
		} else {
			writeTGZ(t, p, files)
		}
		top, err := List(p, "")
		if err != nil || strings.Join(names(top), ",") != "readme.md,src/" {
			t.Fatalf("%s top = %v, %v", name, names(top), err)
		}
		src, _ := List(p, "src")
		if strings.Join(names(src), ",") != "src/lib/,src/main.go" {
			t.Fatalf("%s src = %v", name, names(src))
		}
		b, err := ReadFile(p, "src/lib/util.go", 1<<20)
		if err != nil || string(b) != "package lib" {
			t.Fatalf("%s read = %q, %v", name, b, err)
		}
	}
}

func TestExtract_SelectedItemsAndEverything(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.zip")
	writeZip(t, p, map[string]string{"readme.md": "r", "src/main.go": "m", "src/lib/util.go": "u"})
	out := filepath.Join(dir, "out")
	if _, err := Extract(context.Background(), p, []string{"src/lib"}, out, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(out, "lib", "util.go")); err != nil || string(b) != "u" {
		t.Fatalf("selected folder: %q %v", b, err)
	}
	all := filepath.Join(dir, "all")
	if _, err := Extract(context.Background(), p, nil, all, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(all, "src", "main.go")); err != nil {
		t.Fatal(err)
	}
}

func TestExtract_RefusesZipSlip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "evil.zip")
	writeZip(t, p, map[string]string{"../../outside.txt": "pwned"})
	if _, err := Extract(context.Background(), p, nil, filepath.Join(dir, "out"), nil); err == nil {
		t.Fatal("an entry escaping the destination must be refused")
	}
	if _, err := os.Stat(filepath.Join(dir, "outside.txt")); !os.IsNotExist(err) {
		t.Fatal("nothing may be written outside the destination")
	}
}

func TestZip_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photos")
	os.MkdirAll(filepath.Join(src, "2026"), 0o755)
	os.WriteFile(filepath.Join(src, "2026", "a.jpg"), []byte("jpeg"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("n"), 0o644)
	dst := filepath.Join(dir, "out.zip")
	var last int64
	if _, err := Zip(context.Background(), []string{src, filepath.Join(dir, "notes.txt")}, dst, func(d, _ int64) { last = d }); err != nil {
		t.Fatal(err)
	}
	if last != 5 {
		t.Fatalf("progress = %d", last)
	}
	b, err := ReadFile(dst, "photos/2026/a.jpg", 100)
	if err != nil || string(b) != "jpeg" {
		t.Fatalf("read back %q %v", b, err)
	}
	if _, err := Zip(context.Background(), []string{src}, dst, nil); err == nil {
		t.Fatal("an existing archive must not be replaced")
	}
}

func TestSupported(t *testing.T) {
	for n, want := range map[string]bool{"a.zip": true, "b.TAR.GZ": true, "c.tgz": true, "d.tar.bz2": true, "e.rar": false, "f.txt": false} {
		if Supported(n) != want {
			t.Errorf("Supported(%q) != %v", n, want)
		}
	}
}

type tarItem struct {
	name, content, link string
	kind                byte
}

func writeTar(t *testing.T, path string, items ...tarItem) {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, it := range items {
		h := &tar.Header{Name: it.name, Typeflag: it.kind, Mode: 0o644, Size: int64(len(it.content)), Linkname: it.link}
		if it.kind == tar.TypeDir {
			h.Mode = 0o755
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(it.content))
	}
	tw.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTar_DuplicatesHardLinksAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.tar")
	writeTar(t, p,
		tarItem{name: "./", kind: tar.TypeDir}, // "tar -c ."
		tarItem{name: "./app.conf", content: "old", kind: tar.TypeReg},
		tarItem{name: "./app.conf", content: "newer", kind: tar.TypeReg}, // appended with "tar -r"
		tarItem{name: "./bin/tool", content: "elf", kind: tar.TypeReg},
		tarItem{name: "./bin/alias", link: "./bin/tool", kind: tar.TypeLink},
		tarItem{name: "./bin/current", link: "tool", kind: tar.TypeSymlink},
		tarItem{name: "./bin/loop1", link: "./bin/loop2", kind: tar.TypeLink},
		tarItem{name: "./bin/loop2", link: "./bin/loop1", kind: tar.TypeLink},
	)
	top, err := List(p, "")
	if err != nil || !slices.Equal(names(top), []string{"app.conf", "bin/"}) {
		t.Fatalf("top = %v, %v", names(top), err)
	}
	if b, err := ReadFile(p, "app.conf", 100); err != nil || string(b) != "newer" {
		t.Fatalf("the last copy counts: %q %v", b, err)
	}
	if b, err := ReadFile(p, "bin/alias", 100); err != nil || string(b) != "elf" {
		t.Fatalf("a hard link reads as its file: %q %v", b, err)
	}
	out := filepath.Join(dir, "out")
	var done, total int64
	skipped, err := Extract(context.Background(), p, nil, out, func(d, n int64) { done, total = d, n })
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 3 {
		t.Fatalf("skipped = %d, want the symbolic link and the two looping links", skipped)
	}
	if done != total || total != 5+3+3 {
		t.Fatalf("progress %d of %d", done, total)
	}
	for f, want := range map[string]string{"app.conf": "newer", "bin/tool": "elf", "bin/alias": "elf"} {
		if b, err := os.ReadFile(filepath.Join(out, f)); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v", f, b, err)
		}
	}
	// Selecting only the link still brings its data.
	only := filepath.Join(dir, "only")
	if _, err := Extract(context.Background(), p, []string{"bin/alias"}, only, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(only, "alias")); err != nil || string(b) != "elf" {
		t.Fatalf("alias = %q, %v", b, err)
	}
}

func TestZip_OneEncryptedMemberDoesNotBlockOthers(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.zip")
	writeZip(t, p, map[string]string{"open.txt": "fine", "secret.txt": "hidden"})
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	// Set the "encrypted" flag of secret.txt in its central directory entry (flags are at
	// offset 8, the name at 46).
	at := bytes.LastIndex(b, []byte("secret.txt")) - 46
	if at < 0 || string(b[at:at+4]) != "PK\x01\x02" {
		t.Fatal("central directory entry not found")
	}
	b[at+8] |= 1
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(p, "open.txt", 100); err != nil || string(b) != "fine" {
		t.Fatalf("open.txt: %q %v", b, err)
	}
	if _, err := ReadFile(p, "secret.txt", 100); !errors.Is(err, ErrEncrypted) {
		t.Fatalf("secret.txt: %v", err)
	}
	if _, err := Extract(context.Background(), p, []string{"open.txt"}, filepath.Join(dir, "o"), nil); err != nil {
		t.Fatalf("extracting the other item: %v", err)
	}
	if _, err := Extract(context.Background(), p, nil, filepath.Join(dir, "all"), nil); !errors.Is(err, ErrEncrypted) {
		t.Fatalf("extracting everything should name the problem: %v", err)
	}
}

func TestZip_LeavesItselfOutAndRefusesTwoOfAName(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	for _, f := range []string{"src/a.txt", "one/x.txt", "two/x.txt"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
		os.WriteFile(filepath.Join(dir, f), []byte("a"), 0o644)
	}
	dst := filepath.Join(src, "src.zip") // inside the folder being zipped
	if _, err := Zip(context.Background(), []string{src}, dst, nil); err != nil {
		t.Fatal(err)
	}
	all, err := Index(dst)
	if err != nil || !slices.Equal(names(all), []string{"src/", "src/a.txt"}) {
		t.Fatalf("entries = %v, %v", names(all), err)
	}
	two := filepath.Join(dir, "two.zip")
	if _, err := Zip(context.Background(), []string{filepath.Join(dir, "one/x.txt"), filepath.Join(dir, "two/x.txt")}, two, nil); err == nil {
		t.Fatal("two items with one name would overwrite each other when extracted")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*tmp-*")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}
