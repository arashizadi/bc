package termpane

import (
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
)

// The VT emulator encodes only unmodified special keys. Modified ones (Shift+F5,
// Ctrl+Left, Alt+PgUp, ...) are encoded here the way xterm does, which is what shells,
// editors, and TUI programs expect: CSI 1;m X for cursor keys and F1-F4, CSI n;m ~ for
// the rest, where m = 1 + Shift(1) + Alt(2) + Ctrl(4).

var csiFinal = map[rune]byte{
	uv.KeyUp: 'A', uv.KeyDown: 'B', uv.KeyRight: 'C', uv.KeyLeft: 'D',
	uv.KeyHome: 'H', uv.KeyEnd: 'F',
	uv.KeyF1: 'P', uv.KeyF2: 'Q', uv.KeyF3: 'R', uv.KeyF4: 'S',
}

var csiTilde = map[rune]int{
	uv.KeyInsert: 2, uv.KeyDelete: 3, uv.KeyPgUp: 5, uv.KeyPgDown: 6,
	uv.KeyF5: 15, uv.KeyF6: 17, uv.KeyF7: 18, uv.KeyF8: 19,
	uv.KeyF9: 20, uv.KeyF10: 21, uv.KeyF11: 23, uv.KeyF12: 24,
}

// modifiedKeySeq returns the xterm sequence for a special key pressed with Shift, Alt,
// and/or Ctrl, or "" when the emulator's own encoding applies.
func modifiedKeySeq(k uv.Key) string {
	m := 1
	if k.Mod.Contains(uv.ModShift) {
		m++
	}
	if k.Mod.Contains(uv.ModAlt) {
		m += 2
	}
	if k.Mod.Contains(uv.ModCtrl) {
		m += 4
	}
	if m == 1 {
		return ""
	}
	if f, ok := csiFinal[k.Code]; ok {
		return "\x1b[1;" + strconv.Itoa(m) + string(f)
	}
	if n, ok := csiTilde[k.Code]; ok {
		return "\x1b[" + strconv.Itoa(n) + ";" + strconv.Itoa(m) + "~"
	}
	return ""
}
