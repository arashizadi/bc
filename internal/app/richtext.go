//go:build !norich

package app

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"charm.land/glamour/v2"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/charmbracelet/x/ansi"
)

// Rich text previews: syntax highlighting (chroma) and rendered Markdown (glamour). Builds
// with the norich tag leave both out (richtext_none.go) and show plain text.
//
// Input is always sanitized first, so the only escape sequences in the output are the
// colors added here (glamour's output additionally goes through keepSGR). Every output
// line carries its own colors: a preview can be scrolled and clipped line by line.

const richBuilt = true

// lexerFor picks a lexer by file name, then by a #! line. nil: no highlighting.
func lexerFor(name string, first string) chroma.Lexer {
	l := lexers.Match(filepath.Base(name))
	if l == nil {
		if rest, ok := strings.CutPrefix(first, "#!"); ok {
			l = lexers.Get(shebangLanguage(rest))
		}
	}
	if l == nil || l.Config().Name == "plaintext" {
		return nil
	}
	return chroma.Coalesce(l)
}

// highlightLines returns colored copies of lines, or nil when the language is unknown or
// the text is too large to highlight quickly.
func highlightLines(name string, lines []string, dark bool) (out []string) {
	defer contain("highlight "+name, func() { out = nil })
	if len(lines) == 0 || len(lines) > highlightMaxLines {
		return nil
	}
	lexer := lexerFor(name, lines[0])
	if lexer == nil {
		return nil
	}
	text := strings.Join(lines, "\n")
	if len(text) > highlightMaxBytes {
		return nil
	}
	style := styles.Get("github-dark")
	if !dark {
		style = styles.Get("github")
	}
	it, err := lexer.Tokenise(nil, text)
	if err != nil {
		return nil
	}
	out = make([]string, 0, len(lines))
	var cur strings.Builder
	for tok := it(); tok != chroma.EOF; tok = it() {
		on, off := tokenSGR(style.Get(tok.Type))
		for i, part := range strings.Split(tok.Value, "\n") {
			if i > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			if part == "" {
				continue
			}
			cur.WriteString(on)
			cur.WriteString(part)
			cur.WriteString(off)
		}
	}
	out = append(out, cur.String())
	if len(out) != len(lines) {
		return nil // the lexer changed the text; show it plain rather than misaligned
	}
	return out
}

// tokenSGR returns the escape sequences that turn a token's style on and off. Only what
// was turned on is turned off, so a surrounding background (the dialog fill) survives.
func tokenSGR(e chroma.StyleEntry) (on, off string) {
	var codes, resets []string
	if e.Colour.IsSet() {
		codes = append(codes, "38;2;"+strconv.Itoa(int(e.Colour.Red()))+";"+strconv.Itoa(int(e.Colour.Green()))+";"+strconv.Itoa(int(e.Colour.Blue())))
		resets = append(resets, "39")
	}
	if e.Bold == chroma.Yes {
		codes = append(codes, "1")
		resets = append(resets, "22")
	}
	if e.Italic == chroma.Yes {
		codes = append(codes, "3")
		resets = append(resets, "23")
	}
	if len(codes) == 0 {
		return "", ""
	}
	return "\x1b[" + strings.Join(codes, ";") + "m", "\x1b[" + strings.Join(resets, ";") + "m"
}

// trimStyledSpace drops the trailing padding glamour adds to every line (each space
// styled on its own, which makes lines many times longer than their text).
func trimStyledSpace(l string) string {
	w := ansi.StringWidth(strings.TrimRight(ansi.Strip(l), " "))
	if w < ansi.StringWidth(l) {
		l = ansi.Truncate(l, w, "")
	}
	return compactSGR(l)
}

// renderMarkdown renders Markdown source (already sanitized) for a width of w cells.
func renderMarkdown(src string, w int, dark bool) (lines []string, err error) {
	defer contain("markdown", func() { lines, err = nil, errors.New("this text cannot be rendered") })
	style := "dark"
	if !dark {
		style = "light"
	}
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle(style),
		glamour.WithWordWrap(max(20, w-4)),
		glamour.WithChromaFormatter("terminal16m"),
	)
	if err != nil {
		return nil, err
	}
	out, err := r.Render(src)
	if err != nil {
		return nil, err
	}
	lines = strings.Split(strings.TrimRight(out, "\n"), "\n")
	for i, l := range lines {
		lines[i] = trimStyledSpace(keepSGR(l)) // keepSGR drops anything but colors (e.g. OSC 8 links)
	}
	for len(lines) > 0 && strings.TrimSpace(ansi.Strip(lines[0])) == "" {
		lines = lines[1:]
	}
	return lines, nil
}
