package termpane

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestModifiedKeySeq(t *testing.T) {
	cases := []struct {
		key  uv.Key
		want string
	}{
		{uv.Key{Code: uv.KeyF11}, ""}, // unmodified: the emulator's encoding
		{uv.Key{Code: uv.KeyF11, Mod: uv.ModShift}, "\x1b[23;2~"},
		{uv.Key{Code: uv.KeyF5, Mod: uv.ModCtrl}, "\x1b[15;5~"},
		{uv.Key{Code: uv.KeyF12, Mod: uv.ModCtrl | uv.ModShift}, "\x1b[24;6~"},
		{uv.Key{Code: uv.KeyF1, Mod: uv.ModShift}, "\x1b[1;2P"},
		{uv.Key{Code: uv.KeyLeft, Mod: uv.ModCtrl}, "\x1b[1;5D"},
		{uv.Key{Code: uv.KeyPgUp, Mod: uv.ModAlt}, "\x1b[5;3~"},
		{uv.Key{Code: 'a', Mod: uv.ModCtrl}, ""}, // control characters stay with the emulator
	}
	for _, c := range cases {
		if got := modifiedKeySeq(c.key); got != c.want {
			t.Errorf("%s: got %q, want %q", c.key.String(), got, c.want)
		}
	}
}
