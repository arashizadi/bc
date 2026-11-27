//go:build windows

package remote

import (
	"net"
	"os"
	"time"

	"github.com/Microsoft/go-winio"
)

// The Windows OpenSSH agent listens on a named pipe; SSH_AUTH_SOCK may override it.
func init() {
	agentDialer = func() (net.Conn, error) {
		pipe := os.Getenv("SSH_AUTH_SOCK")
		if pipe == "" {
			pipe = `\\.\pipe\openssh-ssh-agent`
		}
		timeout := 2 * time.Second
		return winio.DialPipe(pipe, &timeout)
	}
}
