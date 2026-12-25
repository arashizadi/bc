package app

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func needRich(t *testing.T) {
	t.Helper()
	if !richBuilt {
		t.Skip("built with norich")
	}
}

func TestHighlightLines_ColorsCodeAndKeepsText(t *testing.T) {
	needRich(t)
	src := []string{"package main", "", "// say hi", `func main() { println("hi", 42) }`}
	got := highlightLines("main.go", src, true)
	if len(got) != len(src) {
		t.Fatalf("got %d lines, want %d", len(got), len(src))
	}
	for i := range src {
		if ansi.Strip(got[i]) != src[i] {
			t.Fatalf("line %d text changed: %q -> %q", i, src[i], ansi.Strip(got[i]))
		}
		if keepSGR(got[i]) != got[i] {
			t.Fatalf("line %d has escape sequences other than colors: %q", i, got[i])
		}
	}
	if !strings.Contains(got[0], "\x1b[38;2;") || !strings.Contains(got[3], "\x1b[38;2;") {
		t.Fatalf("keywords should be colored: %q", got)
	}
	if strings.Contains(strings.Join(got, ""), "\x1b[0m") {
		t.Fatal("tokens must reset only what they set, so the dialog background survives")
	}
	if light := highlightLines("main.go", src, false); light[0] == got[0] {
		t.Fatal("light themes should use a light style")
	}
}

func TestHighlightLines_SkipsPlainUnknownAndHuge(t *testing.T) {
	needRich(t)
	for _, name := range []string{"notes.txt", "data.unknown-ext", "README"} {
		if got := highlightLines(name, []string{"just text"}, true); got != nil {
			t.Errorf("%s should not be highlighted: %q", name, got)
		}
	}
	if highlightLines("x.go", nil, true) != nil {
		t.Fatal("no lines, nothing to do")
	}
	huge := make([]string, highlightMaxLines+1)
	if highlightLines("x.go", huge, true) != nil {
		t.Fatal("very long files stay plain (highlighting must stay quick)")
	}
}

func TestHighlightLines_Shebang(t *testing.T) {
	needRich(t)
	for _, first := range []string{"#!/usr/bin/env python3", "#!/bin/bash", "#!/usr/bin/env -S node --flag"} {
		if highlightLines("script", []string{first, "x = 1"}, true) == nil {
			t.Errorf("%q should pick a language", first)
		}
	}
	if shebangLanguage("/usr/bin/env python3.12 -u") != "python" {
		t.Fatal("versioned interpreters map to their language")
	}
}

func TestRenderMarkdown_RendersAndStaysInert(t *testing.T) {
	needRich(t)
	src := strings.Join(safeLines("# Title\n\nSome *emphasis* and a [looks-safe](https://evil.example/) link.\n\n- one\n- two\n\n```go\nfunc x() {}\n```\n"+hostileOSC8+"\n"), "\n")
	lines, err := renderMarkdown(src, 60, true)
	if err != nil || len(lines) == 0 {
		t.Fatalf("render: %v %q", err, lines)
	}
	text := ansi.Strip(strings.Join(lines, "\n"))
	if strings.Contains(text, "# Title") || !strings.Contains(text, "Title") {
		t.Fatalf("the heading should be rendered, not shown as source:\n%s", text)
	}
	if !strings.Contains(text, "evil.example") {
		t.Fatalf("a link's destination must stay visible:\n%s", text)
	}
	if strings.TrimSpace(ansi.Strip(lines[0])) == "" {
		t.Fatal("leading blank lines are trimmed")
	}
	frame := strings.Join(lines, "\n")
	assertInert(t, frame)
	if len(frame) > 40*len(text) {
		t.Fatalf("rendered lines should not carry styled padding: %d bytes for %d of text", len(frame), len(text))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > 60 {
			t.Fatalf("line %d is %d cells wide, more than the 60 asked for: %q", i, w, ansi.Strip(l))
		}
	}
}

// pngFile writes a w×h PNG whose top half is red and bottom half blue.
func pngFile(t *testing.T, dir string, w, h int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{R: 255, A: 255}
			if y >= h/2 {
				c = color.NRGBA{B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	p := filepath.Join(dir, "pic.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestImageBlocks_HalfBlocksKeepColorsAndFit(t *testing.T) {
	p := pngFile(t, t.TempDir(), 40, 40)
	lines, info, err := renderImageFile(p, 10, 5, true)
	if err != nil {
		t.Fatal(err)
	}
	if info != "png 40×40" {
		t.Fatalf("info %q", info)
	}
	if len(lines) != 5 {
		t.Fatalf("a square image in 10×5 cells is 5 rows of half blocks, got %d", len(lines))
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != 10 {
			t.Fatalf("row %d is %d cells wide", i, w)
		}
		if keepSGR(l) != l {
			t.Fatalf("row %d has more than colors: %q", i, l)
		}
	}
	if !strings.Contains(lines[0], "38;2;255;0;0") || !strings.Contains(lines[4], "48;2;0;0;255") {
		t.Fatalf("top should be red and bottom blue: %q / %q", lines[0], lines[4])
	}
	// A wide image is limited by the width and keeps its aspect ratio.
	wide := image.NewNRGBA(image.Rect(0, 0, 100, 10))
	if got := imageBlocks(wide, 20, 20, true); len(got) != 1 || ansi.StringWidth(got[0]) != 20 {
		t.Fatalf("wide image: %d rows of %d", len(got), ansi.StringWidth(got[0]))
	}
}

func TestDecodeImage_RefusesHugeClaims(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	// IHDR follows the 8-byte signature: length, "IHDR", width, height, ..., CRC.
	binary.BigEndian.PutUint32(b[16:], 30000)
	binary.BigEndian.PutUint32(b[20:], 30000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	if _, _, err := renderImageBytes(b, 10, 10, true); err != errImageTooLarge {
		t.Fatalf("a 900-megapixel claim must be refused before decoding, got %v", err)
	}
	if _, _, err := renderImageBytes([]byte("not an image"), 10, 10, true); err == nil {
		t.Fatal("garbage is an error")
	}
}

func TestProbe_BuiltinImagePreview(t *testing.T) {
	p := pngFile(t, t.TempDir(), 8, 8)
	opts := previewProbeOptions{Media: true, Image: true, Backend: mediaBackendBuiltin, Cols: 8, Rows: 4, Dark: true}
	msg := previewProbeCmd(1, p, opts)().(previewProbeMsg)
	if !msg.Picture || len(msg.Rendered) != 4 {
		t.Fatalf("picture=%v rows=%d", msg.Picture, len(msg.Rendered))
	}
	if !strings.Contains(strings.Join(msg.Meta, "\n"), "png 8×8") {
		t.Fatalf("meta should name the format and size: %q", msg.Meta)
	}
	opts.Image = false
	if msg := previewProbeCmd(1, p, opts)().(previewProbeMsg); len(msg.Rendered) != 0 {
		t.Fatal("image previews can be turned off")
	}
}

func TestPreview_ImageHasNoLineNumbers(t *testing.T) {
	root := t.TempDir()
	p := pngFile(t, root, 8, 8)
	m := newTestModel(t, root, root)
	m.width, m.height = 140, 40
	m.previewBackend = mediaBackendBuiltin
	m.previewMediaOn, m.previewImageOn = true, true
	cmd := m.openFilePreview(p)
	m = applyAll(t, m, cmd)
	if m.previewMode != previewImage {
		t.Fatalf("mode %v", m.previewMode)
	}
	if strings.Contains(m.renderFilePreviewModal(), " 1 │ ") {
		t.Fatal("pictures have no line-number gutter")
	}
}

// applyAll runs cmd (and the commands batched in it) and feeds every message to Update.
func applyAll(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			next, more := m.Update(msg)
			m = next.(model)
			queue = append(queue, more)
		}
	}
	return m
}

func TestPreview_MarkdownRenderedTabShowsSource(t *testing.T) {
	needRich(t)
	root := t.TempDir()
	p := filepath.Join(root, "README.md")
	writeFile(t, p, "# Hello\n\nSome **bold** words.\n")
	m := newTestModel(t, root, root)
	m.width, m.height = 140, 40
	m = applyAll(t, m, m.openFilePreview(p))
	if m.previewMode != previewMarkdown {
		t.Fatalf("Markdown opens rendered, mode %v", m.previewMode)
	}
	view := ansi.Strip(m.renderFilePreviewModal())
	if strings.Contains(view, "# Hello") || strings.Contains(view, "**bold**") || strings.Contains(view, " 1 │ ") {
		t.Fatalf("rendered view shows source or line numbers:\n%s", view)
	}
	if !strings.Contains(view, "Tab  source") {
		t.Fatalf("the hint should offer the source view:\n%s", view)
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m = next.(model)
	view = ansi.Strip(m.renderFilePreviewModal())
	if m.previewMode != previewPlain || !strings.Contains(view, "# Hello") || !strings.Contains(view, " 1 │ ") {
		t.Fatalf("Tab shows the numbered source:\n%s", view)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m = next.(model); m.previewMode != previewMarkdown {
		t.Fatal("Tab again shows the rendered view")
	}
}

func TestPreview_CodeIsHighlightedAndStaleResultsDropped(t *testing.T) {
	needRich(t)
	root := t.TempDir()
	goFile := filepath.Join(root, "a.go")
	writeFile(t, goFile, "package a\n\nfunc A() {}\n")
	other := filepath.Join(root, "b.go")
	writeFile(t, other, "package b\n")
	m := newTestModel(t, root, root)
	m.width, m.height = 140, 40
	first := m.openFilePreview(goFile)
	m = applyAll(t, m, m.openFilePreview(other))
	if !strings.Contains(m.previewLines[0], "\x1b[38;2;") {
		t.Fatalf("code should be highlighted: %q", m.previewLines)
	}
	m = applyAll(t, m, first) // the first file's results arrive late
	if m.previewPath != other || ansi.Strip(m.previewLines[0]) != "package b" {
		t.Fatalf("a superseded preview must not replace the current one: %q", m.previewLines)
	}
	if m.togglePreviewSource() {
		t.Fatal("Tab does nothing for code")
	}
}

func TestPreview_LeavingMarkdownClearsToggle(t *testing.T) {
	needRich(t)
	root := t.TempDir()
	md := filepath.Join(root, "x.md")
	writeFile(t, md, "# A\n")
	m := newTestModel(t, root, root)
	m.width, m.height = 140, 40
	m = applyAll(t, m, m.openFilePreview(md))
	m.openPreviewText("checksum://", "Checksums", []string{"abc  x"}, nil)
	if m.previewRendered != nil || m.togglePreviewSource() || m.previewMode != previewPlain {
		t.Fatal("generated text must not inherit the previous Markdown view")
	}
}

func TestReadFileHead_ReadsOnlyTheHeadAndKeepsUTF8(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.txt")
	writeFile(t, p, strings.Repeat("é", previewMaxBytes)) // 2 bytes each: twice the limit
	b, err := readFileHead(p, previewMaxBytes+1)          // the cut falls inside a character
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > previewMaxBytes+1 || !utf8.Valid(b) {
		t.Fatalf("head of %d bytes, valid=%v", len(b), utf8.Valid(b))
	}
	for _, tc := range []struct{ in, want string }{
		{"abc", "abc"}, {"ab\xc3", "ab"}, {"a\xe2\x82", "a"}, {"a\xe2\x82\xac", "a\xe2\x82\xac"}, {"", ""},
	} {
		if got := string(trimPartialRune([]byte(tc.in))); got != tc.want {
			t.Errorf("trimPartialRune(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestInfoPane_HighlightsCode(t *testing.T) {
	needRich(t)
	p := filepath.Join(t.TempDir(), "x.py")
	writeFile(t, p, "def f():\n    return 1\n")
	lines, _, note := fileHead(p)
	if note != "" || len(lines) != 2 || !strings.Contains(lines[0], "\x1b[38;2;") {
		t.Fatalf("lines=%q note=%q", lines, note)
	}
}

func TestThemeIsDark(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	for preset, want := range map[string]bool{"minimal-dark": true, "minimal-light": false, "high-contrast": true} {
		m.themeOverride = preset
		if m.themeIsDark() != want {
			t.Errorf("%s: dark=%v", preset, !want)
		}
	}
	m.themeOverride = "terminal"
	if !m.themeIsDark() {
		t.Fatal("terminal colors count as dark until the terminal answers")
	}
	next, _ := m.Update(tea.BackgroundColorMsg{Color: color.White})
	m = next.(model)
	if m.themeIsDark() || richDark.Load() {
		t.Fatal("a light terminal background switches previews to light styles")
	}
	m.themeOverride = ""
	m.applyCurrentTheme()
}
