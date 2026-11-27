package session

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingAndBadJSON_Table(t *testing.T) {
	tests := []struct {
		name    string
		prep    func(string) string
		wantOk  bool
		wantErr bool
	}{
		{
			name:    "missing file",
			prep:    func(root string) string { return filepath.Join(root, "missing.json") },
			wantOk:  false,
			wantErr: false,
		},
		{
			name: "bad json",
			prep: func(root string) string {
				p := filepath.Join(root, "bad.json")
				_ = os.WriteFile(p, []byte("{"), 0o644)
				return p
			},
			wantOk:  false,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			p := tc.prep(root)
			_, ok, err := Load(p)
			if ok != tc.wantOk {
				t.Fatalf("ok got %t want %t", ok, tc.wantOk)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("err got %v wantErr=%t", err, tc.wantErr)
			}
		})
	}
}

func TestSaveError_Table(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{
			name:    "path is directory",
			path:    t.TempDir(),
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Save(tc.path, State{})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err got %v wantErr=%t", err, tc.wantErr)
			}
		})
	}
}

func TestLoad_RejectsDuplicateKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(p, []byte(`{"left_path":"/a","left_path":"/b"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(p); err == nil {
		t.Fatal("duplicate keys must be rejected rather than silently picking one")
	}
}
