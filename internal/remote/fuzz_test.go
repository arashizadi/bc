package remote

import (
	"strings"
	"testing"
)

func FuzzParseSSHConfig(f *testing.F) {
	f.Add("Host pi\n  HostName 192.168.1.10\n  User me\n  Port 2222\n")
	f.Add("Host *\nProxyJump bastion\nHost a b\n IdentityFile ~/.ssh/k\n")
	f.Add("Host\n\tPort notanumber\n=\n")
	f.Fuzz(func(t *testing.T, cfg string) {
		for _, h := range ParseSSHConfig(strings.NewReader(cfg)) {
			if h.Port < 0 || h.Port > 65535 {
				t.Fatalf("port out of range: %+v", h)
			}
		}
	})
}
