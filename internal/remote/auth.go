package remote

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// QuestionKind tells the UI how to ask.
type QuestionKind string

const (
	AskPassword   QuestionKind = "password"   // secret text
	AskPassphrase QuestionKind = "passphrase" // secret text for a private key
	AskHostKey    QuestionKind = "hostkey"    // yes/no: trust an unknown host key
	AskChallenge  QuestionKind = "challenge"  // keyboard-interactive prompt (may be secret)
)

// Question is something the connection needs from the user.
type Question struct {
	Kind   QuestionKind
	Text   string
	Secret bool
}

// Prompter asks the user a question. It must be safe to call from any goroutine and return
// ErrCanceled (or ctx.Err) when the user declines.
type Prompter func(ctx context.Context, q Question) (string, error)

// ErrCanceled is returned when the user declines a prompt.
var ErrCanceled = errors.New("canceled by user")

// authMethods builds methods in OpenSSH's order of preference: agent, keys, then
// keyboard-interactive and password (prompted, never stored).
func authMethods(ctx context.Context, p Profile, ask Prompter) ([]ssh.AuthMethod, func()) {
	var agentSigners func() ([]ssh.Signer, error)
	cleanup := func() {}
	if conn, err := dialAgent(); err == nil {
		agentSigners = agent.NewClient(conn).Signers
		cleanup = func() { conn.Close() }
	}
	// One method for all keys: the SSH client tries each method name only once, so keys
	// from files would never be offered after the agent's were refused.
	methods := []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		var fromAgent []ssh.Signer
		if agentSigners != nil {
			fromAgent, _ = agentSigners() // a broken agent must not stop the key files
		}
		return orderSigners(fromAgent, keySigners(ctx, p, ask), p.KeyPath != ""), nil
	})}
	if ask != nil {
		methods = append(methods,
			ssh.RetryableAuthMethod(ssh.KeyboardInteractive(func(name, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i, q := range questions {
					text := strings.TrimSpace(strings.Join([]string{name, instruction, q}, " "))
					a, err := ask(ctx, Question{Kind: AskChallenge, Text: text, Secret: !echos[i]})
					if err != nil {
						return nil, err
					}
					answers[i] = a
				}
				return answers, nil
			}), 3),
			ssh.RetryableAuthMethod(ssh.PasswordCallback(func() (string, error) {
				return ask(ctx, Question{Kind: AskPassword, Text: fmt.Sprintf("Password for %s@%s", p.User, p.Host), Secret: true})
			}), 3),
		)
	}
	return methods, cleanup
}

// candidateKeys lists private keys to try: the profile's, then OpenSSH defaults.
func candidateKeys(p Profile) []string {
	var out []string
	if k := strings.TrimSpace(p.KeyPath); k != "" {
		out = append(out, ExpandHome(k))
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, n := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			out = append(out, filepath.Join(home, ".ssh", n))
		}
	}
	return out
}

// orderSigners puts the key configured for the connection first (servers allow only a few
// attempts), then the agent's keys, then the other files. A key the agent holds is signed
// by the agent, so its file's passphrase is not asked for.
func orderSigners(fromAgent, files []ssh.Signer, configured bool) []ssh.Signer {
	held := map[string]ssh.Signer{}
	for _, s := range fromAgent {
		held[string(s.PublicKey().Marshal())] = s
	}
	var first []ssh.Signer
	if configured && len(files) > 0 {
		first, files = files[:1], files[1:]
	}
	var out []ssh.Signer
	seen := map[string]bool{}
	for _, s := range slices.Concat(first, fromAgent, files) {
		id := string(s.PublicKey().Marshal())
		if seen[id] {
			continue
		}
		seen[id] = true
		if a, ok := held[id]; ok {
			s = a
		}
		out = append(out, s)
	}
	return out
}

// keySigners reads the private key files. The first one is the configured key, when there
// is one and it can be read. An encrypted key asks for its passphrase only when the server
// accepts the key, if its public half can be read without it.
func keySigners(ctx context.Context, p Profile, ask Prompter) []ssh.Signer {
	var signers []ssh.Signer
	seen := map[string]bool{}
	for _, path := range candidateKeys(p) {
		if seen[path] {
			continue
		}
		seen[path] = true
		pem, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		s, err := ssh.ParsePrivateKey(pem)
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) && ask != nil {
			locked := &lockedKey{ctx: ctx, path: path, pem: pem, ask: ask, pub: missing.PublicKey}
			if locked.pub == nil {
				locked.pub = publicHalf(path)
			}
			if locked.pub != nil {
				signers = append(signers, locked)
				continue
			}
			s, err = locked.unlock()
		}
		if err == nil {
			signers = append(signers, s)
		}
	}
	return signers
}

// publicHalf reads path's .pub file, or returns nil.
func publicHalf(path string) ssh.PublicKey {
	b, err := os.ReadFile(path + ".pub")
	if err != nil {
		return nil
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(b)
	if err != nil {
		return nil
	}
	return pub
}

// lockedKey is an encrypted private key that is decrypted when it has to sign.
type lockedKey struct {
	ctx  context.Context
	path string
	pem  []byte
	ask  Prompter
	pub  ssh.PublicKey
	open ssh.Signer
}

func (k *lockedKey) PublicKey() ssh.PublicKey { return k.pub }

func (k *lockedKey) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	return k.SignWithAlgorithm(rand, data, "")
}

func (k *lockedKey) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	s, err := k.unlock()
	if err != nil {
		return nil, err
	}
	if as, ok := s.(ssh.AlgorithmSigner); ok && algorithm != "" {
		return as.SignWithAlgorithm(rand, data, algorithm)
	}
	return s.Sign(rand, data)
}

// unlock asks for the passphrase, up to three times.
func (k *lockedKey) unlock() (ssh.Signer, error) {
	if k.open != nil {
		return k.open, nil
	}
	text := "Passphrase for " + k.path
	for try := 1; ; try++ {
		pass, err := k.ask(k.ctx, Question{Kind: AskPassphrase, Text: text, Secret: true})
		if err != nil {
			return nil, err
		}
		s, err := ssh.ParsePrivateKeyWithPassphrase(k.pem, []byte(pass))
		if err == nil {
			k.open = s
			return s, nil
		}
		if try == 3 || !errors.Is(err, x509.IncorrectPasswordError) {
			return nil, fmt.Errorf("%s: %w", k.path, err)
		}
		text = "Wrong passphrase, try again: " + k.path
	}
}

// agentDialer is replaced per platform (named pipe on Windows, unix socket elsewhere).
var agentDialer func() (net.Conn, error)

// UseAgent controls whether ssh-agent keys are offered (tests turn it off for isolation).
var UseAgent = true

func dialAgent() (net.Conn, error) {
	if agentDialer == nil || !UseAgent {
		return nil, errors.New("no ssh agent support")
	}
	return agentDialer()
}
