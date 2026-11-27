package remote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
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
	var methods []ssh.AuthMethod
	cleanup := func() {}
	if conn, err := dialAgent(); err == nil {
		ag := agent.NewClient(conn)
		methods = append(methods, ssh.PublicKeysCallback(ag.Signers))
		cleanup = func() { conn.Close() }
	}
	if signers := keySigners(ctx, p, ask); len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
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
			pass, perr := ask(ctx, Question{Kind: AskPassphrase, Text: "Passphrase for " + path, Secret: true})
			if perr != nil {
				continue
			}
			s, err = ssh.ParsePrivateKeyWithPassphrase(pem, []byte(pass))
		}
		if err == nil {
			signers = append(signers, s)
		}
	}
	return signers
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
