package app

import (
	"bytes"
	"image"
	"image/color"
	_ "image/gif" // registered decoders for the built-in image preview
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/arash/bc/internal/prompt"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Rich previews: code is highlighted, Markdown is rendered (Tab shows the source), and
// images are drawn with half blocks in true color when chafa is not installed. The work
// runs off the UI goroutine; the plain text shows at once and is replaced when it is done.

// richDark tells background work whether the theme is dark. It is set whenever the theme
// or the terminal's reported background changes.
var richDark atomic.Bool

func init() { richDark.Store(true) }

// Highlighting stops at these sizes so it stays quick.
const (
	highlightMaxBytes = 512 << 10
	highlightMaxLines = 10000
)

// shebangLanguage maps "/usr/bin/env python3 -u" to "python".
func shebangLanguage(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	prog := filepath.Base(fields[0])
	if prog == "env" && len(fields) > 1 {
		prog = fields[1]
		if prog == "-S" && len(fields) > 2 {
			prog = fields[2]
		}
	}
	prog = strings.TrimRight(prog, "0123456789.")
	switch prog {
	case "sh", "bash", "zsh", "ksh", "dash", "ash":
		return "bash"
	case "node", "nodejs", "deno", "bun":
		return "javascript"
	case "pwsh", "powershell":
		return "powershell"
	case "python", "ruby", "perl", "php", "lua", "fish", "tclsh", "awk":
		return prog
	}
	return ""
}

// previewMode is what the preview window currently shows.
type previewMode int

const (
	previewPlain    previewMode = iota // text as is (highlighted when possible)
	previewMarkdown                    // rendered Markdown; Tab shows the source
	previewImage                       // a picture: no line numbers
)

// richPreviewMsg delivers highlighted and/or rendered lines for an open preview.
type richPreviewMsg struct {
	Seq      int
	Path     string
	Width    int      // the width Markdown was rendered for
	Code     []string // highlighted source, or nil
	Markdown []string // rendered Markdown, or nil
}

func isMarkdownName(name string) bool {
	switch strings.ToLower(path.Ext(strings.ReplaceAll(name, `\`, "/"))) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mdx":
		return true
	}
	return false
}

// previewBodyWidth is the width of the preview window's text area.
func (m model) previewBodyWidth() int {
	return max(20, max(68, min(m.width-8, 132))-6)
}

// previewBodyRows is how many text rows the preview window shows.
func (m model) previewBodyRows() int {
	return max(6, min(m.height-14-len(m.previewMeta), 26))
}

// startRichPreview records the plain lines of a new preview and, for text, returns the
// background work that highlights or renders them. name picks the language (it may
// differ from the preview path, e.g. inside an archive).
func (m *model) startRichPreview(name string, seq int, text bool) tea.Cmd {
	m.previewName = name
	m.previewSource = m.previewLines
	m.previewMode = previewPlain
	m.previewCode, m.previewRendered = nil, nil
	if !richBuilt || !text || name == "" || len(m.previewLines) == 0 {
		return nil
	}
	return richPreviewCmd(seq, m.previewPath, name, m.previewSource, m.previewBodyWidth(), richDark.Load())
}

func richPreviewCmd(seq int, p, name string, lines []string, width int, dark bool) tea.Cmd {
	return func() tea.Msg {
		msg := richPreviewMsg{Seq: seq, Path: p, Width: width}
		msg.Code = highlightLines(name, lines, dark)
		if isMarkdownName(name) {
			if md, err := renderMarkdown(strings.Join(lines, "\n"), width, dark); err == nil && len(md) > 0 {
				msg.Markdown = md
			}
		}
		if msg.Code == nil && msg.Markdown == nil {
			return nil
		}
		return msg
	}
}

// applyRichPreview installs finished rich lines if the preview still shows that file.
func (m *model) applyRichPreview(msg richPreviewMsg) tea.Cmd {
	if msg.Seq != m.previewReqSeq || msg.Path != m.previewPath || m.previewMode == previewImage ||
		(m.previewByPlugin && m.previewRendered != nil) {
		return nil
	}
	if msg.Markdown != nil && msg.Width != m.previewBodyWidth() {
		// The window was resized while rendering: render again for the new width.
		return richPreviewCmd(msg.Seq, m.previewPath, m.previewName, m.previewSource, m.previewBodyWidth(), richDark.Load())
	}
	if msg.Code != nil {
		m.previewCode = msg.Code
	}
	if msg.Markdown != nil {
		m.previewRendered = msg.Markdown
		m.previewMode = previewMarkdown
		m.previewLines = msg.Markdown
		m.previewScroll = 0
		return nil
	}
	if m.previewMode == previewPlain {
		m.previewLines = m.previewCode
	}
	return nil
}

// togglePreviewSource switches a Markdown preview between rendered and source.
func (m *model) togglePreviewSource() bool {
	switch {
	case m.previewRendered == nil:
		return false
	case m.previewMode == previewMarkdown:
		m.previewMode = previewPlain
		m.previewLines = m.previewSource
		if m.previewCode != nil {
			m.previewLines = m.previewCode
		}
	default:
		m.previewMode = previewMarkdown
		m.previewLines = m.previewRendered
	}
	m.previewScroll = 0
	return true
}

// rerenderPreviewForWidth re-renders a Markdown preview after the window was resized.
func (m *model) rerenderPreviewForWidth() tea.Cmd {
	if m.previewRendered == nil || m.prompts.Kind != prompt.KindFilePreview {
		return nil
	}
	return richPreviewCmd(m.previewReqSeq, m.previewPath, m.previewName, m.previewSource, m.previewBodyWidth(), richDark.Load())
}

// Built-in image preview.

// maxImagePixels refuses images whose header claims more pixels than this (a small
// file can claim to be enormous and exhaust memory when decoded).
const maxImagePixels = 50_000_000

// decodeImage decodes a PNG, JPEG, GIF, BMP, TIFF or WebP image.
func decodeImage(r io.ReadSeeker) (image.Image, string, error) {
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return nil, "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxImagePixels {
		return nil, format, errImageTooLarge
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, format, err
	}
	img, _, err := image.Decode(r)
	return img, format, err
}

type imageError string

func (e imageError) Error() string { return string(e) }

const errImageTooLarge = imageError("image too large to preview")

// renderImageFile renders a local image file for a cols×rows cell area.
func renderImageFile(p string, cols, rows int, dark bool) (lines []string, info string, err error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	return renderImageReader(f, cols, rows, dark)
}

func renderImageReader(r io.ReadSeeker, cols, rows int, dark bool) ([]string, string, error) {
	img, format, err := decodeImage(r)
	if err != nil {
		return nil, "", err
	}
	b := img.Bounds()
	info := format + " " + strconv.Itoa(b.Dx()) + "×" + strconv.Itoa(b.Dy())
	return imageBlocks(img, cols, rows, dark), info, nil
}

func renderImageBytes(data []byte, cols, rows int, dark bool) ([]string, string, error) {
	return renderImageReader(bytes.NewReader(data), cols, rows, dark)
}

// imageBlocks draws img with "▀" half blocks: each cell shows two pixels, the upper one
// in the foreground color and the lower one in the background color. Half-block pixels
// are roughly square, so the aspect ratio is kept. Transparent areas blend into the
// theme's background.
func imageBlocks(img image.Image, cols, rows int, dark bool) []string {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 || cols <= 0 || rows <= 0 {
		return nil
	}
	// The target grid is pw × ph pixels (ph = 2 per row), scaled to fit.
	scale := min(float64(cols)/float64(w), float64(rows*2)/float64(h))
	pw, ph := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	if ph%2 == 1 {
		ph++
	}
	bg := [3]uint32{0x1e, 0x1e, 0x1e}
	if !dark {
		bg = [3]uint32{0xff, 0xff, 0xff}
	}
	px := func(x, y int) [3]uint32 {
		// Average a few samples from the source area of this target pixel.
		x0, x1 := b.Min.X+x*w/pw, b.Min.X+max(x*w/pw+1, (x+1)*w/pw)
		y0, y1 := b.Min.Y+y*h/ph, b.Min.Y+max(y*h/ph+1, (y+1)*h/ph)
		stepX, stepY := max(1, (x1-x0)/3), max(1, (y1-y0)/3)
		var r, g, bl, n uint32
		for sy := y0; sy < y1 && sy < b.Max.Y; sy += stepY {
			for sx := x0; sx < x1 && sx < b.Max.X; sx += stepX {
				c := color.NRGBAModel.Convert(img.At(sx, sy)).(color.NRGBA)
				a := uint32(c.A)
				r += (uint32(c.R)*a + bg[0]*(255-a)) / 255
				g += (uint32(c.G)*a + bg[1]*(255-a)) / 255
				bl += (uint32(c.B)*a + bg[2]*(255-a)) / 255
				n++
			}
		}
		if n == 0 {
			return bg
		}
		return [3]uint32{r / n, g / n, bl / n}
	}
	out := make([]string, 0, ph/2)
	var sb strings.Builder
	for y := 0; y < ph; y += 2 {
		sb.Reset()
		var lastFg, lastBg [3]uint32
		for x := 0; x < pw; x++ {
			fg, bgc := px(x, y), px(x, y+1)
			if x == 0 || fg != lastFg {
				sb.WriteString("\x1b[38;2;" + rgb(fg) + "m")
			}
			if x == 0 || bgc != lastBg {
				sb.WriteString("\x1b[48;2;" + rgb(bgc) + "m")
			}
			sb.WriteString("▀")
			lastFg, lastBg = fg, bgc
		}
		sb.WriteString("\x1b[m")
		out = append(out, sb.String())
	}
	return out
}

func rgb(c [3]uint32) string {
	return strconv.Itoa(int(c[0])) + ";" + strconv.Itoa(int(c[1])) + ";" + strconv.Itoa(int(c[2]))
}
