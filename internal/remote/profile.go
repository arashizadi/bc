package remote

type Profile struct {
	Name    string `yaml:"name,omitempty"`
	Type    string `yaml:"type,omitempty"`
	Host    string `yaml:"host,omitempty"`
	User    string `yaml:"user,omitempty"`
	Port    int    `yaml:"port,omitempty"`
	KeyPath string `yaml:"key_path,omitempty"`
	// Backend selects "native" (SSH+SFTP in-process) or "cli" (ssh/scp binaries).
	// Empty means native, unless ~/.ssh/config needs ProxyJump/ProxyCommand for the host.
	Backend string `yaml:"backend,omitempty"`
}
