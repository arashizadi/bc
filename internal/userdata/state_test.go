package userdata

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestUserData_Table(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "userdata.json")
	def := State{
		RenderShadows: true,
		RenderIcons:   true,
		CaretStyle:    "bar",
		QueuePolicy:   "skip",
		ThemePreset:   "minimal-dark",
	}

	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{
			name: "ensure creates when missing",
			run: func(t *testing.T) {
				got, err := Ensure(path, def)
				if err != nil {
					t.Fatal(err)
				}
				if got.CaretStyle != def.CaretStyle || !got.RenderShadows {
					t.Fatalf("unexpected ensure created state: %#v", got)
				}
			},
		},
		{
			name: "save and load",
			run: func(t *testing.T) {
				in := State{
					RenderShadows: false,
					RenderIcons:   false,
					CaretStyle:    "block",
					QueuePolicy:   "overwrite",
					ThemePreset:   "terminal",
				}
				if err := Save(path, in); err != nil {
					t.Fatal(err)
				}
				got, found, err := Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if !found {
					t.Fatal("expected found user data")
				}
				if !reflect.DeepEqual(got, in) {
					t.Fatalf("load mismatch got=%#v want=%#v", got, in)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, tc.run)
	}
}
