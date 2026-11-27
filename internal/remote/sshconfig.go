package remote

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// HostEntry is one concrete "Host" block from an OpenSSH client config.
type HostEntry struct {
	Alias        string
	HostName     string
	User         string
	Port         int
	IdentityFile string
	// NeedsCLI is set when the block uses directives the native client does not implement
	// (ProxyJump, ProxyCommand); such hosts are reached through the ssh/scp binaries.
	NeedsCLI bool
}

// ParseSSHConfig reads concrete host aliases (wildcard patterns are skipped).
func ParseSSHConfig(r io.Reader) []HostEntry {
	var out []HostEntry
	var cur *HostEntry
	flush := func() {
		if cur != nil && cur.Alias != "" && !strings.ContainsAny(cur.Alias, "*?!") {
			if cur.HostName == "" {
				cur.HostName = cur.Alias
			}
			out = append(out, *cur)
		}
		cur = nil
	}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, " ")
		if !ok {
			key, val, ok = strings.Cut(line, "=")
			if !ok {
				continue
			}
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(val), "=")), `"`)
		switch key {
		case "host":
			flush()
			fields := strings.Fields(val)
			if len(fields) == 0 {
				continue // "Host" without a pattern: nothing to define
			}
			cur = &HostEntry{Alias: fields[0], Port: 22}
		case "match":
			flush()
		}
		if cur == nil {
			continue
		}
		switch key {
		case "hostname":
			cur.HostName = val
		case "user":
			cur.User = val
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 && p <= 65535 {
				cur.Port = p
			}
		case "identityfile":
			if cur.IdentityFile == "" {
				cur.IdentityFile = val
			}
		case "proxyjump", "proxycommand":
			if !strings.EqualFold(val, "none") {
				cur.NeedsCLI = true
			}
		}
	}
	flush()
	return out
}

// LoadSSHConfig parses ~/.ssh/config, returning nil when it does not exist.
func LoadSSHConfig() []HostEntry {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	f, err := os.Open(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		return nil
	}
	defer f.Close()
	return ParseSSHConfig(f)
}

// ExpandHome expands a leading "~" to the user's home directory.
func ExpandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
