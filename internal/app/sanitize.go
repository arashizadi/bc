package app

import (
	"strings"
	"unicode/utf8"
)

// Untrusted text — file names, file contents, remote listings and output, error messages
// and model replies — must never reach the terminal as control sequences. A file could
// otherwise carry an OSC 8 hyperlink that shows one address and opens another, an OSC 52
// clipboard write, a title change, or cursor movement that redraws other parts of the
// screen. Bubble Tea's renderer happens to drop some of these, but bc does not rely on it:
// everything below is applied where such text enters the view.

// isSpoofer reports Unicode format characters that reorder or hide text (bidirectional
// overrides and isolates), used to disguise file names ("invoice‮fdp.exe").
func isSpoofer(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	case r == 0x200E || r == 0x200F || r == 0x061C:
		return true
	}
	return false
}

// needsCleaning reports whether s holds control characters, C1 controls, invalid UTF-8,
// or bidi controls. It allocates nothing, so clean text costs one scan.
func needsCleaning(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c < 0x20 || c == 0x7f:
			return true
		case c < 0x80:
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			return true
		}
		if (r >= 0x80 && r < 0xa0) || isSpoofer(r) {
			return true
		}
		i += size - 1
	}
	return false
}

// clean rewrites s, showing control characters as '·'. tabs sets what a tab becomes.
func clean(s, tabs string) string {
	if !needsCleaning(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == '\t':
			b.WriteString(tabs)
		case r == utf8.RuneError && size <= 1:
			b.WriteRune(utf8.RuneError)
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || isSpoofer(r):
			b.WriteRune('·')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// safeName makes a single-line label (a file name, path, status, or option) inert.
func safeName(s string) string { return clean(s, "·") }

// safeLine makes one line of untrusted content inert; tabs become four spaces.
func safeLine(s string) string { return clean(s, "    ") }

// sanitizeLine is the info pane's name for safeLine.
func sanitizeLine(s string) string { return safeLine(s) }

// safeLines splits untrusted multi-line text and cleans each line.
func safeLines(s string) []string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = safeLine(strings.TrimSuffix(l, "\r"))
	}
	return lines
}

// safeBlock cleans multi-line text but keeps its line breaks.
func safeBlock(s string) string {
	if !needsCleaning(strings.ReplaceAll(s, "\n", "")) {
		return s
	}
	return strings.Join(safeLines(s), "\n")
}

// keepSGR cleans output from tools bc runs for previews (chafa, pdftotext, ffprobe):
// color and style sequences (CSI ... m) are kept, every other escape sequence and
// control character is removed.
func keepSGR(s string) string {
	if !needsCleaning(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c == 0x1b {
			n := escapeLen(s[i:])
			if seq := s[i : i+n]; n >= 3 && seq[1] == '[' && seq[n-1] == 'm' && sgrParams(seq[2:n-1]) {
				b.WriteString(seq)
			}
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == '\t':
			b.WriteString("    ")
		case r == utf8.RuneError && size <= 1:
			b.WriteRune(utf8.RuneError)
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || isSpoofer(r):
			// dropped
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sgrParams reports whether p is a plain SGR parameter list (digits, ';' and ':').
func sgrParams(p string) bool {
	for i := 0; i < len(p); i++ {
		if c := p[i]; (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}

// escapeLen returns the length of the escape sequence at the start of s (which begins
// with ESC): CSI up to its final byte, OSC/DCS/SOS/PM/APC up to BEL or ST, or two bytes.
func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']', 'P', 'X', '^', '_':
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	}
	return 2
}

// compactSGR drops color sequences that style no text and ends a styled line with a single
// reset. s must already be clean (keepSGR output).
func compactSGR(s string) string {
	if !strings.Contains(s, "\x1b[") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	var pending []string // sequences since the last visible character
	styled := false
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			n := escapeLen(s[i:])
			seq := s[i : i+n]
			if seq == "\x1b[m" || seq == "\x1b[0m" {
				pending = pending[:0] // what was set since the last text styled nothing
				if styled {
					pending = append(pending, seq)
				}
			} else {
				pending = append(pending, seq)
			}
			i += n
			continue
		}
		for _, p := range pending {
			b.WriteString(p)
			styled = p != "\x1b[m" && p != "\x1b[0m"
		}
		pending = pending[:0]
		_, size := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+size])
		i += size
	}
	if styled {
		b.WriteString("\x1b[m")
	}
	return b.String()
}
