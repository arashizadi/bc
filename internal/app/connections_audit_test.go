package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arashizadi/bc/internal/remote"
)

func TestKubeContexts_FromYAMLAndKUBECONFIG(t *testing.T) {
	dir := t.TempDir()
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	writeFile(t, one, "apiVersion: v1\nclusters:\n- name: c\ncontexts:\n- context:\n    cluster: c\n    extensions:\n    - extension: {provider: minikube}\n      name: context_info\n  name: minikube\ncurrent-context: minikube\n")
	writeFile(t, two, "contexts: [{name: prod, context: {}}, {name: minikube}]\n")
	t.Setenv("KUBECONFIG", one+string(os.PathListSeparator)+two)
	var got []string
	for _, p := range discoverKubeProfiles() {
		got = append(got, p.Name)
	}
	if !slices.Equal(got, []string{"minikube", "prod"}) {
		t.Fatalf("contexts = %v", got)
	}
}

func TestEditConnection_KeepsWhatTheLineDoesNotShow(t *testing.T) {
	m := newTestModel(t, t.TempDir(), t.TempDir())
	m.cfg.Connections = []remote.Profile{{Name: "a", User: "u", Host: "h", Port: 22, Type: "ssh", Backend: "cli"}}
	m.connEditIndex, m.connectionMode = 0, "edit_saved"
	m.openPrompt("connections", "Edit", "b,u,h,2222")
	m.submitPrompt()
	if c := m.cfg.Connections[0]; c.Name != "b" || c.Port != 2222 || c.Backend != "cli" {
		t.Fatalf("connection = %+v (%s)", c, m.status)
	}
}

func TestRemoveSSHConfigHost_KeepsABackup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg := filepath.Join(home, ".ssh", "config")
	writeFile(t, cfg, "Host a b\r\n  User x\r\n")
	if err := removeSSHConfigHost("a"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(cfg); string(b) != "Host b\r\n  User x\r\n" {
		t.Fatalf("config %q", b)
	}
	if b, _ := os.ReadFile(cfg + ".bc-backup"); string(b) != "Host a b\r\n  User x\r\n" {
		t.Fatalf("backup %q", b)
	}
}
