package remote

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/arashizadi/bc/internal/remote/sshtest"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

func newKey(t *testing.T) (ed25519.PrivateKey, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return priv, s
}

func writeKey(t *testing.T, path string, key crypto.PrivateKey, passphrase string) {
	t.Helper()
	block, err := ssh.MarshalPrivateKey(key, "")
	if passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(key, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
}

// questions answers host keys with yes and passphrases from the list, and records the rest.
func questions(asked *[]QuestionKind, passphrases ...string) Prompter {
	return func(_ context.Context, q Question) (string, error) {
		if q.Kind == AskHostKey {
			return "yes", nil
		}
		*asked = append(*asked, q.Kind)
		if q.Kind == AskPassphrase && len(passphrases) > 0 {
			p := passphrases[0]
			passphrases = passphrases[1:]
			return p, nil
		}
		return "", ErrCanceled
	}
}

func TestDial_KeyFileWorksBesideAnAgentWithOtherKeys(t *testing.T) {
	isolate(t)
	agentKey, _ := newKey(t)
	fileKey, fileSigner := newKey(t)
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: agentKey}); err != nil {
		t.Fatal(err)
	}
	agentDialer = func() (net.Conn, error) {
		a, b := net.Pipe()
		go agent.ServeAgent(ring, b)
		return a, nil
	}
	path := filepath.Join(t.TempDir(), "key")
	writeKey(t, path, fileKey, "open sesame")
	host, port := sshtest.StartWith(t, sshtest.Options{AuthorizedKey: fileSigner.PublicKey()})
	var asked []QuestionKind
	c, err := Dial(t.Context(), Profile{Host: host, Port: port, User: "u", KeyPath: path}, questions(&asked, "wrong", "open sesame"))
	if err != nil {
		t.Fatalf("%v (asked %v)", err, asked)
	}
	c.Close()
	if !slices.Equal(asked, []QuestionKind{AskPassphrase, AskPassphrase}) {
		t.Fatalf("asked %v", asked)
	}
}

func TestDial_NoPassphraseForAKeyTheServerRefuses(t *testing.T) {
	isolate(t)
	fileKey, _ := newKey(t)
	_, other := newKey(t)
	path := filepath.Join(t.TempDir(), "key")
	writeKey(t, path, fileKey, "pw")
	host, port := sshtest.StartWith(t, sshtest.Options{AuthorizedKey: other.PublicKey()})
	var asked []QuestionKind
	if c, err := Dial(t.Context(), Profile{Host: host, Port: port, User: "u", KeyPath: path}, questions(&asked)); err == nil {
		c.Close()
		t.Fatal("no credential was valid")
	}
	if slices.Contains(asked, AskPassphrase) {
		t.Fatalf("asked %v", asked)
	}
}

func TestOrderSigners_ConfiguredKeyFirstAndAgentSignsItsOwn(t *testing.T) {
	_, a := newKey(t)
	_, b := newKey(t)
	_, c := newKey(t)
	fileA := &lockedKey{pub: a.PublicKey()}
	got := orderSigners([]ssh.Signer{b, a}, []ssh.Signer{fileA, c}, true)
	if len(got) != 3 || got[0] != a || got[1] != b || got[2] != c {
		t.Fatalf("order = %v", got)
	}
}

func TestDial_UsesTheHostKeyTypeThatIsKnown(t *testing.T) {
	kh := isolate(t)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecSigner, _ := ssh.NewSignerFromKey(ec)
	_, edSigner := newKey(t)
	host, port := sshtest.StartWith(t, sshtest.Options{HostKeys: []ssh.Signer{ecSigner, edSigner}})
	ctx := t.Context()
	pw := func(_ context.Context, q Question) (string, error) {
		if q.Kind == AskHostKey {
			t.Error("the host is known already")
		}
		return sshtest.Password, nil
	}
	for _, s := range []ssh.Signer{ecSigner, edSigner} {
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, s.PublicKey())
		if err := os.WriteFile(kh, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Dial(ctx, Profile{Host: host, Port: port, User: "u"}, pw)
		if err != nil {
			t.Fatalf("known %s: %v", s.PublicKey().Type(), err)
		}
		c.Close()
	}
}

func TestAppendKnownHost_AfterALineWithoutNewline(t *testing.T) {
	kh := isolate(t)
	_, a := newKey(t)
	_, b := newKey(t)
	if err := os.WriteFile(kh, []byte(knownhosts.Line([]string{"one"}, a.PublicKey())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendKnownHost(kh, "two:22", nil, b.PublicKey()); err != nil {
		t.Fatal(err)
	}
	check, err := knownhosts.New(kh)
	if err != nil {
		t.Fatal(err)
	}
	any := &net.TCPAddr{IP: net.IPv4zero}
	if err := check("one:22", any, a.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := check("two:22", any, b.PublicKey()); err != nil {
		t.Fatal(err)
	}
}

func TestParseSSHConfig_PatternsTabsAndFirstValue(t *testing.T) {
	cfg := "User everyone\nHost\tweb  db\n\tHostName\t%h.example.org\nHost=pi\n\tPort=2200\n\tPort 99\nMatch host web\n\tPort 7\n" +
		"Host *.corp !old.corp\n\tProxyJump gate\nHost new.corp old.corp\n\tHostName 10.0.0.1\nHost *\n\tUser late\n\tIdentityFile \"~/my key\"\n"
	got := map[string]HostEntry{}
	for _, h := range ParseSSHConfig(strings.NewReader(cfg)) {
		got[h.Alias] = h
	}
	want := map[string]HostEntry{
		"web":      {Alias: "web", HostName: "web.example.org", User: "everyone", Port: 22, IdentityFile: "~/my key"},
		"db":       {Alias: "db", HostName: "db.example.org", User: "everyone", Port: 22, IdentityFile: "~/my key"},
		"pi":       {Alias: "pi", HostName: "pi", User: "everyone", Port: 2200, IdentityFile: "~/my key"},
		"new.corp": {Alias: "new.corp", HostName: "10.0.0.1", User: "everyone", Port: 22, IdentityFile: "~/my key", NeedsCLI: true},
		"old.corp": {Alias: "old.corp", HostName: "10.0.0.1", User: "everyone", Port: 22, IdentityFile: "~/my key"},
	}
	if len(got) != len(want) {
		t.Fatalf("hosts %+v", got)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s = %+v, want %+v", k, got[k], w)
		}
	}
}

func TestRemoveSSHHost_LeavesEverythingElse(t *testing.T) {
	for _, c := range []struct{ name, in, alias, want string }{
		{"block", "Host a\r\n  User x\r\n\r\n# about b\r\nHost b\r\n  User y\r\n", "a", "\r\n# about b\r\nHost b\r\n  User y\r\n"},
		{"shared line", "Host a b\n  User x\n", "a", "Host b\n  User x\n"},
		{"before Match", "Host a\n  User x\nMatch all\n  Compression yes\n", "a", "Match all\n  Compression yes\n"},
		{"tab", "Host\ta\n\tUser x\nHost b\n", "A", "Host b\n"},
		{"comment inside", "Host a\n  # note\n  User x\nHost b\n", "a", "Host b\n"},
		{"negated rest", "Host a !c\n  User x\nHost b\n", "a", "Host b\n"},
	} {
		if got, ok := RemoveSSHHost(c.in, c.alias); !ok || got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got, ok := RemoveSSHHost("Host b\n", "a"); ok || got != "Host b\n" {
		t.Errorf("absent alias: %q %v", got, ok)
	}
}
