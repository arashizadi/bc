package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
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
	if err := Extract(context.Background(), p, []string{"src/lib"}, out, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(out, "lib", "util.go")); err != nil || string(b) != "u" {
		t.Fatalf("selected folder: %q %v", b, err)
	}
	all := filepath.Join(dir, "all")
	if err := Extract(context.Background(), p, nil, all, nil); err != nil {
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
	if err := Extract(context.Background(), p, nil, filepath.Join(dir, "out"), nil); err == nil {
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
	if err := Zip(context.Background(), []string{src, filepath.Join(dir, "notes.txt")}, dst, func(d, _ int64) { last = d }); err != nil {
		t.Fatal(err)
	}
	if last != 5 {
		t.Fatalf("progress = %d", last)
	}
	b, err := ReadFile(dst, "photos/2026/a.jpg", 100)
	if err != nil || string(b) != "jpeg" {
		t.Fatalf("read back %q %v", b, err)
	}
	if err := Zip(context.Background(), []string{src}, dst, nil); err == nil {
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
