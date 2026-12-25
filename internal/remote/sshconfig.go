package remote

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"slices"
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

// sshBlock is a "Host" block (or the settings before the first one, which apply to all).
type sshBlock struct {
	patterns []string
	never    bool // a Match block with conditions bc does not evaluate
	settings [][2]string
}

// matches follows OpenSSH: one pattern must match, and no negated one may.
func (b sshBlock) matches(alias string) bool {
	hit := false
	for _, p := range b.patterns {
		neg := strings.HasPrefix(p, "!")
		if wildcard(strings.TrimPrefix(p, "!"), alias) {
			if neg {
				return false
			}
			hit = true
		}
	}
	return hit && !b.never
}

// wildcard matches s against an OpenSSH pattern, where * and ? are special.
func wildcard(pattern, s string) bool {
	px, sx, star, mark := 0, 0, -1, 0
	for sx < len(s) {
		switch {
		case px < len(pattern) && pattern[px] == '*':
			star, mark = px, sx
			px++
		case px < len(pattern) && (pattern[px] == '?' || pattern[px] == s[sx]):
			px++
			sx++
		case star >= 0:
			mark++
			px, sx = star+1, mark
		default:
			return false
		}
	}
	return strings.Trim(pattern[px:], "*") == ""
}

// ConfigLine splits an ssh config line into its lower-case keyword and its value. The two
// are separated by spaces, tabs or one "=". It returns "" for blank lines and comments.
func ConfigLine(line string) (key, val string) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return "", ""
	}
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return strings.ToLower(line), ""
	}
	val = strings.TrimSpace(line[i:])
	val = strings.TrimSpace(strings.TrimPrefix(val, "="))
	return strings.ToLower(line[:i]), strings.Trim(val, `"`)
}

// ParseSSHConfig reads the concrete host aliases (patterns are not hosts themselves). As
// in OpenSSH, every block that matches an alias applies, and the first value wins.
func ParseSSHConfig(r io.Reader) []HostEntry {
	blocks := []sshBlock{{patterns: []string{"*"}}}
	var aliases []string
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		key, val := ConfigLine(sc.Text())
		switch key {
		case "":
		case "host":
			b := sshBlock{}
			for _, p := range strings.Fields(val) {
				p = strings.Trim(p, `"`)
				b.patterns = append(b.patterns, p)
				if p != "" && !strings.ContainsAny(p, "*?!") && !slices.Contains(aliases, p) {
					aliases = append(aliases, p)
				}
			}
			blocks = append(blocks, b)
		case "match":
			blocks = append(blocks, sshBlock{patterns: []string{"*"}, never: !strings.EqualFold(val, "all")})
		default:
			b := &blocks[len(blocks)-1]
			b.settings = append(b.settings, [2]string{key, val})
		}
	}
	out := make([]HostEntry, 0, len(aliases))
	for _, a := range aliases {
		out = append(out, resolveHost(a, blocks))
	}
	return out
}

func resolveHost(alias string, blocks []sshBlock) HostEntry {
	e := HostEntry{Alias: alias}
	proxySet := false
	for _, b := range blocks {
		if !b.matches(alias) {
			continue
		}
		for _, kv := range b.settings {
			val := kv[1]
			switch kv[0] {
			case "hostname":
				if e.HostName == "" {
					e.HostName = strings.ReplaceAll(val, "%h", alias)
				}
			case "user":
				if e.User == "" {
					e.User = val
				}
			case "port":
				if p, err := strconv.Atoi(val); err == nil && p > 0 && p <= 65535 && e.Port == 0 {
					e.Port = p
				}
			case "identityfile":
				if e.IdentityFile == "" {
					e.IdentityFile = val
				}
			case "proxyjump", "proxycommand":
				if !proxySet {
					proxySet = true
					e.NeedsCLI = !strings.EqualFold(val, "none")
				}
			}
		}
	}
	if e.HostName == "" {
		e.HostName = alias
	}
	if e.Port == 0 {
		e.Port = 22
	}
	return e
}

// RemoveSSHHost returns an ssh config without alias. Other names on the same Host line
// keep the block, and every other line stays as it is (comments, line endings, Match
// blocks). ok reports whether the alias was found.
func RemoveSSHHost(cfg, alias string) (out string, ok bool) {
	var b strings.Builder
	var held []string // comments and blank lines that may belong to the next block
	skipping := false
	for line := range strings.Lines(cfg) {
		key, val := ConfigLine(line)
		if key == "host" || key == "match" {
			skipping = false
		}
		if key == "host" {
			var keep []string
			for _, p := range strings.Fields(val) {
				if !strings.EqualFold(strings.Trim(p, `"`), alias) {
					keep = append(keep, p)
				}
			}
			if len(keep) < len(strings.Fields(val)) {
				ok = true
				positive := slices.ContainsFunc(keep, func(p string) bool { return !strings.HasPrefix(p, "!") })
				if !positive {
					skipping, held = true, nil
					continue
				}
				end := line[len(strings.TrimRight(line, "\r\n")):]
				indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
				line = indent + "Host " + strings.Join(keep, " ") + end
			}
		}
		if skipping {
			if key == "" {
				held = append(held, line)
			} else {
				held = nil // it was inside the removed block
			}
			continue
		}
		for _, h := range held {
			b.WriteString(h)
		}
		held = nil
		b.WriteString(line)
	}
	for _, h := range held {
		b.WriteString(h)
	}
	return b.String(), ok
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
