package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/arashizadi/bc/internal/integration"
	"github.com/arashizadi/bc/internal/prompt"
	"github.com/arashizadi/bc/internal/safeexec"
)

type previewProbeMsg struct {
	Seq      int
	Path     string
	Meta     []string
	Rendered []string
	Picture  bool // Rendered is an image (no line numbers)
}

type previewProbeOptions struct {
	Media   bool
	Image   bool
	Video   bool
	Audio   bool
	PDF     bool
	Backend string
	// Cols×Rows is the cell area a rendered image should fit; Dark picks the backdrop for
	// transparent pixels.
	Cols, Rows int
	Dark       bool
}

// probeOptions are the media probe settings for a new preview.
func (m model) probeOptions() previewProbeOptions {
	return previewProbeOptions{
		Media:   m.previewMediaOn,
		Image:   m.previewImageOn,
		Video:   m.previewVideoOn,
		Audio:   m.previewAudioOn,
		PDF:     m.previewPDFOn,
		Backend: m.previewBackend,
		Cols:    m.previewBodyWidth(),
		Rows:    max(6, min(m.height-24, 26)), // leaves room for the metadata the probe adds
		Dark:    richDark.Load(),
	}
}

func (m *model) openFilePreview(path string) tea.Cmd {
	if strings.HasPrefix(path, "ssh://") {
		return m.openRemoteFilePreview(path)
	}
	// The file is read off the UI goroutine: a sleeping drive, or a file that has to be
	// downloaded from the cloud first, must not freeze bc.
	m.previewReqSeq++
	seq := m.previewReqSeq
	ch := make(chan localPreviewMsg, 1)
	go func() {
		msg := localPreviewMsg{Seq: seq, Path: path}
		if msg.Info, msg.Err = os.Stat(path); msg.Err == nil && !msg.Info.Mode().IsRegular() {
			msg.Err = errors.New(uiText("info_special_file", nil, "Special file: no content to show")) // opening a pipe waits for a writer
		}
		if msg.Err == nil {
			msg.Data, msg.Err = readFileHead(path, previewMaxBytes)
		}
		ch <- msg
	}()
	timer := time.NewTimer(previewBudget)
	defer timer.Stop()
	select {
	case msg := <-ch:
		return m.showLocalPreview(msg)
	case <-timer.C:
	}
	m.status = uiText("st_preview_loading", nil, "Loading preview...")
	return func() tea.Msg { return <-ch }
}

// previewBudget is how long the UI waits for a local file's content before going on
// without it.
var previewBudget = 60 * time.Millisecond

// localPreviewMsg carries the head of a local file.
type localPreviewMsg struct {
	Seq  int
	Path string
	Data []byte
	Info os.FileInfo
	Err  error
}

// applyLocalPreview opens a preview whose file took long to read, unless the user went on
// to something else.
func (m *model) applyLocalPreview(msg localPreviewMsg) tea.Cmd {
	if msg.Seq != m.previewReqSeq || m.prompts.Active() {
		return nil
	}
	return m.showLocalPreview(msg)
}

func (m *model) showLocalPreview(msg localPreviewMsg) tea.Cmd {
	if msg.Err != nil {
		m.status = uiText("st_preview_failed", map[string]any{"Value": msg.Err.Error()}, "Preview failed: "+msg.Err.Error())
		return nil
	}
	path, info := msg.Path, msg.Info
	content := uiText("preview_binary_hint", nil, "(binary file preview not available)")
	b, text := asText(msg.Data)
	if text {
		content = string(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
	}
	m.previewPath = path
	m.previewLines = safeLines(content)
	m.previewMeta = []string{
		uiText("preview_meta_path", map[string]any{"Value": safeName(path)}, "Path: "+safeName(path)),
		uiText("preview_meta_size", map[string]any{"Value": fmt.Sprintf("%d B", info.Size())}, fmt.Sprintf("Size: %d B", info.Size())),
		uiText("preview_meta_permissions", map[string]any{"Value": info.Mode().Perm().String()}, "Permissions: "+info.Mode().Perm().String()),
		uiText("preview_meta_modified", map[string]any{"Value": info.ModTime().Local().Format(time.DateTime)}, "Modified: "+info.ModTime().Local().Format(time.DateTime)),
		uiText("preview_meta_probe_pending", nil, "Media metadata: loading..."),
	}
	m.previewScroll = 0
	m.openPrompt(prompt.KindFilePreview, uiText("preview_title", nil, "File Preview"), "")
	m.status = uiText("preview_status_opened", nil, "Opened file preview")
	m.previewReqSeq++
	seq := m.previewReqSeq
	rich := m.startRichPreview(filepath.Base(path), text)
	m.previewByPlugin = false
	if pv, p, ok := m.previewerFor(path); ok {
		// A plugin previewer replaces the built-in rendering (which is the fallback).
		m.previewByPlugin = true
		rich = pluginPreviewCmd(seq, path, pv, p)
	}
	return tea.Batch(rich, previewProbeCmd(seq, path, m.probeOptions()))
}

// openPreviewText shows generated text (e.g. kubectl describe) in the preview window.
// Such previews are read-only: Enter just closes them.
func (m *model) openPreviewText(path, title string, lines, meta []string) {
	m.previewPath = path
	m.previewLines = make([]string, len(lines))
	for i, l := range lines {
		m.previewLines[i] = safeLine(l)
	}
	m.previewMeta = meta
	m.previewScroll = 0
	m.previewReqSeq++ // drop any media probe still in flight
	m.startRichPreview("", false)
	m.previewByPlugin = false
	m.openPrompt(prompt.KindFilePreview, title, "")
	m.status = uiText("preview_status_opened", nil, "Opened file preview")
}

// previewIsText reports a preview of generated text rather than a file.
func (m model) previewIsText() bool {
	return strings.HasPrefix(m.previewPath, kubeScheme) || strings.HasPrefix(m.previewPath, cmdOutputScheme) ||
		m.previewPath == "checksum://" || m.previewPath == "plugins://" || isArcPath(m.previewPath)
}

// remotePreviewMsg carries the head of a remote file read in the background.
type remotePreviewMsg struct {
	Seq  int
	Path string
	Data []byte
	Err  error
}

// openRemoteFilePreview reads the start of a remote file in the background; the preview
// opens when the data arrives (a newer preview request supersedes it).
func (m *model) openRemoteFilePreview(path string) tea.Cmd {
	c, rp, ok := m.resolveSSHPanePath(path)
	if !ok {
		m.status = uiText("st_preview_failed_invalid_remote_path", nil, "Preview failed: invalid remote path")
		return nil
	}
	m.previewReqSeq++
	seq := m.previewReqSeq
	m.status = uiText("st_preview_loading", nil, "Loading preview...")
	var data []byte
	limit := int64(256 << 10)
	if isImageExt(strings.ToLower(filepath.Ext(rp))) && m.previewMediaOn && m.previewImageOn {
		limit = 16 << 20 // an image is only decodable when it is read whole
	}
	run := m.remoteCmd(c, func(ctx context.Context, fsys remoteFS) error {
		var err error
		data, err = fsys.readHead(ctx, rp, limit)
		return err
	})
	return func() tea.Msg {
		err := run()
		return remotePreviewMsg{Seq: seq, Path: path, Data: data, Err: err}
	}
}

// showRemotePreview opens the preview for a finished remote read.
func (m *model) showRemotePreview(msg remotePreviewMsg) tea.Cmd {
	if msg.Seq != m.previewReqSeq || m.prompts.Active() {
		return nil // superseded, or the user is doing something else by now
	}
	if msg.Err != nil {
		m.status = uiText("st_preview_failed", map[string]any{"Value": msg.Err.Error()}, "Preview failed: "+msg.Err.Error())
		return nil
	}
	path := msg.Path
	c, rp, ok := m.resolveSSHPanePath(path)
	if !ok {
		return nil
	}
	out := msg.Data // the whole file for images; text shows the first previewMaxBytes
	content := uiText("preview_binary_hint", nil, "(binary file preview not available)")
	head := out
	if len(head) >= previewMaxBytes { // cut there by the read, or cut here
		head = trimPartialRune(head[:previewMaxBytes])
	}
	head, text := asText(head)
	if text {
		content = string(bytes.ReplaceAll(head, []byte("\r\n"), []byte("\n")))
	}
	m.previewPath = path
	m.previewLines = safeLines(content)
	name := c.Name
	if name == "" {
		name = c.User + "@" + c.Host
	}
	m.previewMeta = []string{
		uiText("preview_meta_path", map[string]any{"Value": safeName(rp)}, "Path: "+safeName(rp)),
		uiText("preview_meta_size", map[string]any{"Value": "remote"}, "Size: remote"),
		uiText("preview_meta_permissions", map[string]any{"Value": "remote"}, "Permissions: remote"),
		uiText("preview_meta_modified", map[string]any{"Value": "remote"}, "Modified: remote"),
		"Connection: " + name,
	}
	m.previewScroll = 0
	m.openPrompt(prompt.KindFilePreview, uiText("preview_title", nil, "File Preview"), "")
	m.status = uiText("preview_status_opened", nil, "Opened file preview")
	m.previewReqSeq++
	rich := m.startRichPreview(filepath.Base(rp), text)
	if !text && isImageExt(strings.ToLower(filepath.Ext(rp))) && m.previewMediaOn && m.previewImageOn {
		// External tools cannot read a remote file; the picture is decoded here.
		opts := m.probeOptions()
		lines, info, err := renderImageBytes(out, opts.Cols, opts.Rows, opts.Dark)
		if err == nil {
			m.previewLines, m.previewMode = lines, previewImage
			m.previewMeta = append(m.previewMeta, "Image: "+info)
		} else {
			m.previewMeta = append(m.previewMeta, uiText("preview_image_render_failed", nil, "Image render: unavailable")+" ("+err.Error()+")")
		}
	}
	return rich
}

// previewMaxBytes is how much of a file the preview window shows.
const previewMaxBytes = 256 << 10

// readFileHead reads at most n bytes of a file (a preview never loads a whole large file).
// A multi-byte character cut at the end is dropped, so the head of a text file is still
// valid UTF-8.
func readFileHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	got, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	if got == n {
		return trimPartialRune(buf), nil
	}
	return buf[:got], nil
}

// trimPartialRune drops an incomplete UTF-8 sequence at the end of b.
func trimPartialRune(b []byte) []byte {
	for i := 1; i <= utf8.UTFMax && i <= len(b); i++ {
		c := b[len(b)-i]
		if c < 0x80 {
			return b // ASCII: nothing was cut
		}
		if utf8.RuneStart(c) {
			if r, size := utf8.DecodeRune(b[len(b)-i:]); r == utf8.RuneError && size <= 1 {
				return b[:len(b)-i] // a lead byte whose sequence was cut
			}
			return b
		}
	}
	return b
}

// asText returns b as UTF-8 text, or false when it is not text. Files with a UTF-16 byte
// order mark, as Windows programs write them, are converted.
func asText(b []byte) ([]byte, bool) {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		b = b[3:]
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	}
	if order == nil {
		return b, isLikelyText(b)
	}
	units := make([]uint16, (len(b)-2)/2)
	for i := range units {
		units[i] = order.Uint16(b[2+2*i:])
	}
	if n := len(units); n > 0 && utf16.IsSurrogate(rune(units[n-1])) && units[n-1] < 0xdc00 {
		units = units[:n-1] // cut in the middle of a pair
	}
	out := []byte(string(utf16.Decode(units)))
	return out, bytes.IndexByte(out, 0) < 0
}

func isLikelyText(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	return utf8.Valid(b)
}

func previewProbeCmd(seq int, path string, opts previewProbeOptions) tea.Cmd {
	return func() tea.Msg {
		meta, rendered := probeMediaDetails(path, opts)
		picture := false
		if len(rendered) > 0 && rendered[0] == pictureMark {
			picture, rendered = true, rendered[1:]
		}
		return previewProbeMsg{Seq: seq, Path: path, Meta: meta, Rendered: rendered, Picture: picture}
	}
}

// pictureMark leads rendered lines that are a picture rather than text.
const pictureMark = "\x00picture"

func probeMediaDetails(path string, opts previewProbeOptions) ([]string, []string) {
	if !opts.Media {
		return []string{uiText("preview_meta_probe_disabled", nil, "Media metadata: disabled in Preferences")}, nil
	}
	_, name := filepath.Split(path)
	ext := strings.ToLower(filepath.Ext(name))
	if opts.Backend == mediaBackendBuiltin {
		meta := []string{uiText("preview_meta_backend_builtin", nil, "Media backend: builtin-fallback (external probing disabled)")}
		if isImageExt(ext) && opts.Image {
			return builtinImagePreview(path, meta, opts, true)
		}
		return meta, nil
	}
	if isPDFExt(ext) {
		if !opts.PDF {
			return []string{uiText("preview_pdf_disabled", nil, "PDF preview: disabled in Preferences")}, renderMediaTextPreview([]string{uiText("preview_pdf_disabled", nil, "PDF preview: disabled in Preferences")})
		}
		return probePDFDetails(path, opts)
	}
	if isImageExt(ext) {
		if !opts.Image {
			return []string{uiText("preview_image_disabled", nil, "Image preview: disabled in Preferences")}, nil
		}
		return probeImageDetails(path, opts)
	}
	audio := isAudioExt(ext)
	video := isVideoExt(ext)
	if !audio && !video {
		return nil, nil
	}
	if audio && !opts.Audio {
		return []string{uiText("preview_audio_disabled", nil, "Audio metadata: disabled in Preferences")}, nil
	}
	if video && !opts.Video {
		return []string{uiText("preview_video_disabled", nil, "Video metadata: disabled in Preferences")}, nil
	}
	if lines, ok := probeMediaViaFFprobe(path); ok {
		if video {
			if thumb, ok := probeVideoThumbnail(path, opts); ok {
				return lines, thumb
			}
		}
		return lines, renderMediaTextPreview(lines)
	}
	if lines, ok := probeMediaViaFFmpeg(path); ok {
		if video {
			if thumb, ok := probeVideoThumbnail(path, opts); ok {
				return lines, thumb
			}
		}
		return lines, renderMediaTextPreview(lines)
	}
	lines := []string{uiText("preview_meta_probe_failed", nil, "Media metadata: unavailable")}
	return lines, renderMediaTextPreview(lines)
}

func isAudioExt(ext string) bool {
	switch ext {
	case ".mp3", ".wav", ".flac", ".m4a", ".aac", ".ogg", ".opus", ".wma":
		return true
	default:
		return false
	}
}

func isVideoExt(ext string) bool {
	switch ext {
	case ".mp4", ".mkv", ".mov", ".webm", ".avi", ".wmv", ".flv", ".mpeg", ".mpg", ".m4v":
		return true
	default:
		return false
	}
}

func probeMediaViaFFprobe(path string) ([]string, bool) {
	ffprobePath, err := lookTool("ffprobe")
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	cmd := safeexec.CommandContext(ctx, ffprobePath,
		"-v", "error",
		"-show_entries", "format=duration,bit_rate,size,format_name:stream=codec_type,codec_name,width,height,sample_rate,channels",
		"-of", "json", path,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	var payload struct {
		Streams []struct {
			CodecType  string `json:"codec_type"`
			CodecName  string `json:"codec_name"`
			Width      int    `json:"width"`
			Height     int    `json:"height"`
			SampleRate string `json:"sample_rate"`
			Channels   int    `json:"channels"`
		} `json:"streams"`
		Format struct {
			FormatName string `json:"format_name"`
			Duration   string `json:"duration"`
			BitRate    string `json:"bit_rate"`
			Size       string `json:"size"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &payload, ffprobeJSON); err != nil {
		return nil, false
	}
	lines := []string{uiText("preview_meta_probe_ready", nil, "Media metadata:")}
	if payload.Format.FormatName != "" {
		lines = append(lines, "Format: "+payload.Format.FormatName)
	}
	if payload.Format.Duration != "" {
		lines = append(lines, "Duration: "+payload.Format.Duration+" s")
	}
	if payload.Format.BitRate != "" {
		lines = append(lines, "Bitrate: "+payload.Format.BitRate+" bps")
	}
	for _, s := range payload.Streams {
		switch s.CodecType {
		case "video":
			lines = append(lines, "Video: "+s.CodecName+fmt.Sprintf(" %dx%d", s.Width, s.Height))
		case "audio":
			audio := "Audio: " + s.CodecName
			if s.SampleRate != "" {
				audio += " " + s.SampleRate + "Hz"
			}
			if s.Channels > 0 {
				audio += fmt.Sprintf(" ch=%d", s.Channels)
			}
			lines = append(lines, audio)
		}
	}
	return lines, true
}

func probeMediaViaFFmpeg(path string) ([]string, bool) {
	ffmpegPath, err := lookTool("ffmpeg")
	if err != nil {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	// Without an output file ffmpeg prints the metadata and exits non-zero at once; with one
	// it would decode the whole file.
	cmd := safeexec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-i", path)
	out, _ := cmd.CombinedOutput()
	if ctx.Err() != nil || len(out) == 0 {
		return nil, false
	}
	text := string(out)
	lines := []string{uiText("preview_meta_probe_ready", nil, "Media metadata:"), "Backend: ffmpeg"}
	reDur := regexp.MustCompile(`Duration:\s*([0-9:.]+),`)
	reBr := regexp.MustCompile(`bitrate:\s*([0-9]+\s*kb/s|N/A)`)
	reAud := regexp.MustCompile(`Audio:\s*([^\n\r]+)`)
	reVid := regexp.MustCompile(`Video:\s*([^\n\r]+)`)
	if m := reDur.FindStringSubmatch(text); len(m) > 1 {
		lines = append(lines, "Duration: "+strings.TrimSpace(m[1]))
	}
	if m := reBr.FindStringSubmatch(text); len(m) > 1 {
		lines = append(lines, "Bitrate: "+strings.TrimSpace(m[1]))
	}
	if m := reVid.FindStringSubmatch(text); len(m) > 1 {
		lines = append(lines, "Video: "+strings.TrimSpace(m[1]))
	}
	if m := reAud.FindStringSubmatch(text); len(m) > 1 {
		lines = append(lines, "Audio: "+strings.TrimSpace(m[1]))
	}
	return lines, true
}

func isImageExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tiff", ".tif":
		return true
	default:
		return false
	}
}

func isPDFExt(ext string) bool {
	return ext == ".pdf"
}

func renderMediaTextPreview(lines []string) []string {
	out := []string{uiText("preview_media_text_title", nil, "Media Preview"), ""}
	out = append(out, lines...)
	return out
}

// chafaSize is chafa's --size for the preview area.
func chafaSize(opts previewProbeOptions) string {
	cols, rows := opts.Cols, opts.Rows
	if cols <= 0 || rows <= 0 {
		cols, rows = 72, 28
	}
	return fmt.Sprintf("--size=%dx%d", cols, rows)
}

// builtinImagePreview draws an image without external tools.
func builtinImagePreview(path string, meta []string, opts previewProbeOptions, withInfo bool) ([]string, []string) {
	lines, info, err := renderImageFile(path, opts.Cols, opts.Rows, opts.Dark)
	if err != nil {
		return append(meta, uiText("preview_image_render_failed", nil, "Image render: unavailable")+" ("+err.Error()+")"), nil
	}
	if withInfo {
		meta = append(meta, "Image: "+info)
	}
	meta = append(meta, uiText("preview_image_builtin", nil, "Image render: built-in (install chafa for finer detail)"))
	return meta, append([]string{pictureMark}, lines...)
}

func probeVideoThumbnail(path string, opts previewProbeOptions) ([]string, bool) {
	ffmpegPath, err := lookTool("ffmpeg")
	if err != nil {
		return nil, false
	}
	chafaPath, chafaErr := lookTool("chafa")
	tmp, err := os.CreateTemp("", "bc-video-thumb-*.png")
	if err != nil {
		return nil, false
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	extract := safeexec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-loglevel", "error", "-ss", "00:00:01", "-i", path, "-frames:v", "1", "-y", tmpPath)
	if err := extract.Run(); err != nil {
		return nil, false
	}
	if chafaErr != nil {
		lines, _, err := renderImageFile(tmpPath, opts.Cols, opts.Rows, opts.Dark)
		if err != nil {
			return nil, false
		}
		return append([]string{pictureMark}, lines...), true
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel2()
	render := safeexec.CommandContext(ctx2, chafaPath, "--format=symbols", chafaSize(opts), tmpPath)
	out, err := render.Output()
	if err != nil || len(out) == 0 {
		return nil, false
	}
	lines := strings.Split(string(bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n"))), "\n")
	return append([]string{pictureMark}, lines...), true
}

func probePDFDetails(path string, opts previewProbeOptions) ([]string, []string) {
	if opts.Backend == mediaBackendBuiltin {
		lines := []string{uiText("preview_pdf_backend_builtin", nil, "PDF preview: builtin fallback active (external parser disabled)")}
		return lines, renderMediaTextPreview(lines)
	}
	pdftotextPath, err := lookTool("pdftotext")
	if err != nil {
		lines := []string{uiText("preview_pdf_unavailable", nil, "PDF preview: pdftotext not installed")}
		return lines, renderMediaTextPreview(lines)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	cmd := safeexec.CommandContext(ctx, pdftotextPath, "-f", "1", "-l", "1", "-nopgbrk", path, "-")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		lines := []string{uiText("preview_pdf_failed", nil, "PDF preview: unavailable")}
		return lines, renderMediaTextPreview(lines)
	}
	text := strings.TrimSpace(string(bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n"))))
	lines := []string{uiText("preview_pdf_title", nil, "PDF Preview (page 1)")}
	for ln := range strings.SplitSeq(text, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		lines = append(lines, ln)
		if len(lines) > 120 {
			lines = append(lines, "...")
			break
		}
	}
	if len(lines) == 1 {
		lines = append(lines, uiText("preview_pdf_empty", nil, "(no extractable text on page 1)"))
	}
	return []string{uiText("preview_meta_probe_ready", nil, "Media metadata:"), "Format: pdf"}, lines
}

func probeImageDetails(path string, opts previewProbeOptions) ([]string, []string) {
	ffprobePath, ffprobeErr := lookTool("ffprobe")
	chafaPath, chafaErr := lookTool("chafa")
	meta := []string{uiText("preview_meta_probe_ready", nil, "Media metadata:")}
	if ffprobeErr == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
		defer cancel()
		cmd := safeexec.CommandContext(ctx, ffprobePath,
			"-v", "error",
			"-select_streams", "v:0",
			"-show_entries", "stream=codec_name,width,height,pix_fmt",
			"-show_entries", "format=format_name",
			"-of", "json", path,
		)
		out, err := cmd.Output()
		if err == nil {
			var payload struct {
				Streams []struct {
					CodecName string `json:"codec_name"`
					Width     int    `json:"width"`
					Height    int    `json:"height"`
					PixFmt    string `json:"pix_fmt"`
				} `json:"streams"`
				Format struct {
					FormatName string `json:"format_name"`
				} `json:"format"`
			}
			if json.Unmarshal(out, &payload, ffprobeJSON) == nil {
				if payload.Format.FormatName != "" {
					meta = append(meta, "Format: "+payload.Format.FormatName)
				}
				if len(payload.Streams) > 0 {
					s := payload.Streams[0]
					meta = append(meta, "Image: "+s.CodecName+fmt.Sprintf(" %dx%d", s.Width, s.Height))
					if s.PixFmt != "" {
						meta = append(meta, "Pixel format: "+s.PixFmt)
					}
				}
			}
		}
	}
	if chafaErr != nil {
		return builtinImagePreview(path, meta, opts, len(meta) == 1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
	defer cancel()
	cmd := safeexec.CommandContext(ctx, chafaPath, "--format=symbols", chafaSize(opts), path)
	out, err := cmd.Output()
	if err != nil {
		return builtinImagePreview(path, meta, opts, len(meta) == 1)
	}
	rendered := strings.Split(string(bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n"))), "\n")
	return meta, append([]string{pictureMark}, rendered...)
}

// editorDoneMsg is delivered when an editor that took over the terminal exits.
type editorDoneMsg struct {
	Path   string
	Err    error
	Reader string // the reader that showed the file read-only, or "" for an editor
}

// openInEditor opens path in the configured editor (or the OS opener). Terminal editors are run
// through tea.ExecProcess so they own the terminal while Bubble Tea is suspended.
func (m *model) openInEditor(path string, readOnly bool) (tea.Cmd, error) {
	if strings.HasPrefix(path, "ssh://") {
		if readOnly {
			return m.downloadForViewCmd(path)
		}
		c, rp, ok := m.resolveSSHPanePath(path)
		if !ok {
			return nil, fmt.Errorf("invalid ssh path: %s", path)
		}
		if isToolConn(c) {
			cmd, err := toolEditorCmd(c, rp)
			if err != nil {
				return nil, err
			}
			return tea.ExecProcess(cmd, func(err error) tea.Msg { return editorDoneMsg{Path: path, Err: err} }), nil
		}
		remoteCmd := integration.TerminalEditorCommand() + " " + remoteShellPath(rp)
		cmd := safeexec.Command("ssh", sshCommandArgs(c, remoteCmd, "-t")...)
		return tea.ExecProcess(cmd, func(err error) tea.Msg { return editorDoneMsg{Path: path, Err: err} }), nil
	}
	if isArcPath(path) {
		if !readOnly {
			return nil, errors.New(uiText("m_err_archive_edit", nil, "files in an archive cannot be edited; copy it out first"))
		}
		return copyFromArchiveCmd(path), nil
	}
	if readOnly {
		if cmd, ok, err := m.openInReader(path); ok {
			return cmd, err
		}
	}
	ed, ok := integration.EditorFor(path, readOnly)
	if !ok {
		return nil, integration.OpenPath(path)
	}
	if ed.Terminal {
		return tea.ExecProcess(ed.Cmd, func(err error) tea.Msg { return editorDoneMsg{Path: path, Err: err} }), nil
	}
	if err := ed.Cmd.Start(); err != nil {
		return nil, integration.OpenPath(path)
	}
	go func() { _ = ed.Cmd.Wait() }()
	return nil, nil
}

// ffprobeJSON tolerates invalid UTF-8: media tags frequently contain it and a bad tag
// should not hide the rest of the metadata.
var ffprobeJSON = jsontext.AllowInvalidUTF8(true)

// openFiles opens local files using the configured opener rules (RFC H9). Terminal tools
// run one after another in the foreground; GUI tools and the OS opener start detached.
// The last failure, if any, is left in m.openErr for the caller's status line.
func (m *model) openFiles(paths []string) tea.Cmd {
	m.openErr = ""
	var cmds []tea.Cmd
	for _, p := range paths {
		plan, err := integration.ResolveOpener(m.cfg.Openers, p)
		switch {
		case err != nil:
			m.openErr = uiText("m_err_opener_missing", map[string]any{"Rule": plan.Rule, "Path": filepath.Base(p)}, "Opener for "+plan.Rule+" is not installed")
		case plan.Cmd == nil:
			if err := integration.OpenPath(p); err != nil {
				m.openErr = err.Error()
			}
		case plan.Terminal:
			path := p
			cmds = append(cmds, tea.ExecProcess(plan.Cmd, func(err error) tea.Msg { return editorDoneMsg{Path: path, Err: err} }))
		default:
			if err := plan.Cmd.Start(); err != nil {
				m.openErr = err.Error()
				continue
			}
			go func() { _ = plan.Cmd.Wait() }()
		}
	}
	return tea.Sequence(cmds...)
}

// toolOverrides maps a tool name to an explicit path from config ("tools:"). It is set once
// at startup and only read afterwards, so preview goroutines may use it freely.
var toolOverrides map[string]string

// lookTool finds an external tool (RFC §24): the configured path first, then PATH, then a
// copy bundled in a "tools" folder next to the bc executable.
func lookTool(name string) (string, error) {
	if p := toolOverrides[name]; p != "" {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	if exe, err := os.Executable(); err == nil {
		bundled := filepath.Join(filepath.Dir(exe), "tools", name)
		if runtime.GOOS == "windows" {
			bundled += ".exe"
		}
		if _, err := os.Stat(bundled); err == nil {
			return bundled, nil
		}
	}
	return "", exec.ErrNotFound
}
