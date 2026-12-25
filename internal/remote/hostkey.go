package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// ErrHostKeyChanged means the server presented a key different from the recorded one.
// This is never overridable from the UI: it may indicate a man-in-the-middle attack.
var ErrHostKeyChanged = errors.New("REMOTE HOST KEY CHANGED — refusing to connect (edit known_hosts if the change is expected)")

var knownHostsMu sync.Mutex

// KnownHostsPath is the file used to verify and record host keys.
var KnownHostsPath = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".ssh", "known_hosts")
}

// hostKeyCallback verifies against known_hosts. Unknown hosts are offered to the user with
// their SHA256 fingerprint (trust on first use) and appended when accepted; mismatches fail.
func hostKeyCallback(ctx context.Context, ask Prompter) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		knownHostsMu.Lock()
		defer knownHostsMu.Unlock()
		path := KnownHostsPath()
		if _, err := os.Stat(path); err == nil {
			check, err := knownhosts.New(path)
			if err != nil {
				return fmt.Errorf("read %s: %w", path, err)
			}
			err = check(hostname, remote, key)
			if err == nil {
				return nil
			}
			var keyErr *knownhosts.KeyError
			if !errors.As(err, &keyErr) {
				return err
			}
			if len(keyErr.Want) > 0 {
				return ErrHostKeyChanged
			}
		}
		if ask == nil {
			return fmt.Errorf("unknown host key for %s", hostname)
		}
		fp := ssh.FingerprintSHA256(key)
		answer, err := ask(ctx, Question{Kind: AskHostKey, Text: fmt.Sprintf(
			"The authenticity of host %s can't be established.\n%s key fingerprint is %s.\nTrust it and remember it in known_hosts?",
			hostname, key.Type(), fp)})
		if err != nil || !strings.EqualFold(answer, "yes") {
			return ErrCanceled
		}
		return appendKnownHost(path, hostname, remote, key)
	}
}

// hostKeyAlgorithms prefers the key types known_hosts has for addr, as OpenSSH does.
// Otherwise a server with several keys may present one that was never recorded, which looks
// like a changed key. It returns nil (the defaults) for unknown hosts.
func hostKeyAlgorithms(addr string) []string {
	path := KnownHostsPath()
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	check, err := knownhosts.New(path)
	if err != nil {
		return nil
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil
	}
	probe, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil
	}
	var keyErr *knownhosts.KeyError
	if !errors.As(check(addr, &net.TCPAddr{IP: net.IPv4zero}, probe), &keyErr) || len(keyErr.Want) == 0 {
		return nil
	}
	known := map[string]bool{}
	for _, k := range keyErr.Want {
		known[k.Key.Type()] = true
	}
	if known[ssh.KeyAlgoRSA] {
		known[ssh.KeyAlgoRSASHA512], known[ssh.KeyAlgoRSASHA256] = true, true
	}
	var first, rest []string
	for _, a := range ssh.SupportedAlgorithms().HostKeys {
		if known[a] {
			first = append(first, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(first, rest...)
}

func appendKnownHost(path, hostname string, remote net.Addr, key ssh.PublicKey) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	addrs := []string{knownhosts.Normalize(hostname)}
	if remote != nil {
		if ra := knownhosts.Normalize(remote.String()); ra != addrs[0] {
			addrs = append(addrs, ra)
		}
	}
	line := knownhosts.Line(addrs, key) + "\n"
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 && b[len(b)-1] != '\n' {
		line = "\n" + line // do not glue it to an unfinished last line
	}
	_, err = f.WriteString(line)
	return err
}
