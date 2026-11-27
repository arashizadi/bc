//go:build windows

package trash

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func TestParseInfo_Version2(t *testing.T) {
	path := `C:\Users\me\Documents\report 2026.docx`
	when := time.Date(2026, 11, 20, 14, 3, 0, 0, time.UTC)
	ft := windows.NsecToFiletime(when.UnixNano())
	u := utf16.Encode([]rune(path + "\x00"))
	b := make([]byte, 28+2*len(u))
	binary.LittleEndian.PutUint64(b[0:], 2)
	binary.LittleEndian.PutUint64(b[8:], 12345)
	binary.LittleEndian.PutUint32(b[16:], ft.LowDateTime)
	binary.LittleEndian.PutUint32(b[20:], ft.HighDateTime)
	binary.LittleEndian.PutUint32(b[24:], uint32(len(u)))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[28+2*i:], c)
	}
	f := filepath.Join(t.TempDir(), "$IABC123.docx")
	if err := os.WriteFile(f, b, 0o644); err != nil {
		t.Fatal(err)
	}
	it, err := parseInfo(f)
	if err != nil || it.OriginalPath != path || it.Size != 12345 || !it.Deleted.Equal(when) || it.Name != "report 2026.docx" {
		t.Fatalf("parsed %+v, %v", it, err)
	}
	if _, err := parseInfo(f + "missing"); err == nil {
		t.Fatal("missing file")
	}
}
