package session

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/arashizadi/bc/internal/tabs"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "session.json")
	in := State{
		LeftPath: "/tmp/a", RightPath: "/tmp/b", ActivePane: 1, ShowHidden: true,
		Tabs:      []tabs.NavTab{{Name: "Tab 1", LeftPath: "/tmp/a", RightPath: "/tmp/b"}, {Name: "Tab 2", LeftPath: "/x", RightPath: "/y"}},
		ActiveTab: 1, Layout: "stacked", GlobalSelection: []string{"/tmp/a/f"},
	}
	if err := Save(file, in); err != nil {
		t.Fatal(err)
	}
	out, ok, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected session exists")
	}
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("state mismatch: %#v %#v", in, out)
	}
}
