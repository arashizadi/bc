// Package sshtest provides an in-process SSH server with an in-memory SFTP file system for
// tests. It accepts the password "secret" and answers exec requests with fake /proc metrics.
package sshtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Password is the only credential the server accepts.
const Password = "secret"

const fakeMetrics = "@cpus\n4\n@load\n0.50 0.40 0.30 1/200 999\n@mem\nMemTotal:       8000000 kB\nMemAvailable:   6000000 kB\n@uptime\n12345.6 999.0\n"

// Options change how the test server behaves.
type Options struct {
	// SilentGlobalRequests never answers global requests such as keepalives, like a server
	// behind a dead link.
	SilentGlobalRequests bool
	// AuthorizedKey is accepted besides the password, when set.
	AuthorizedKey ssh.PublicKey
	// HostKeys replaces the generated host key.
	HostKeys []ssh.Signer
}

// Start runs an in-process SSH server (password "secret") whose SFTP subsystem is an
// in-memory file system, and whose exec requests print fake /proc metrics.
func Start(t testing.TB) (host string, port int) {
	return StartWith(t, Options{})
}

// StartWith is Start with options.
func StartWith(t testing.TB, opt Options) (host string, port int) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if string(pass) == Password {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	if opt.AuthorizedKey != nil {
		want := opt.AuthorizedKey.Marshal()
		cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), want) {
				return nil, nil
			}
			return nil, errors.New("denied")
		}
	}
	if len(opt.HostKeys) == 0 {
		opt.HostKeys = []ssh.Signer{signer}
	}
	for _, k := range opt.HostKeys {
		cfg.AddHostKey(k)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	handler := sftp.InMemHandler()
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go serveConn(nc, cfg, handler, opt)
		}
	}()
	a := ln.Addr().(*net.TCPAddr)
	return a.IP.String(), a.Port
}

func serveConn(nc net.Conn, cfg *ssh.ServerConfig, h sftp.Handlers, opt Options) {
	_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	if opt.SilentGlobalRequests {
		go func() {
			for range reqs { // read but never reply
			}
		}()
	} else {
		go ssh.DiscardRequests(reqs)
	}
	for nch := range chans {
		ch, creqs, err := nch.Accept()
		if err != nil {
			continue
		}
		go func() {
			for req := range creqs {
				switch req.Type {
				case "subsystem":
					req.Reply(true, nil)
					srv := sftp.NewRequestServer(ch, h)
					_ = srv.Serve()
					srv.Close()
					return
				case "exec":
					req.Reply(true, nil)
					_, _ = ch.Write([]byte(fakeMetrics))
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					ch.Close()
					return
				default:
					req.Reply(false, nil)
				}
			}
		}()
	}
}
