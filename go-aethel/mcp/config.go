// STATUS: DIAMANT VGT SUPREME
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"go-aethel/security"
)

var (
	validServerIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,39}$`)
	shellMetaPattern     = regexp.MustCompile(`[;&|><` + "`" + `\$\r\n\x00]`)
)

// ServerConfig describes one operator-configured local stdio MCP server.
type ServerConfig struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	WorkDir string            `json:"work_dir,omitempty"`
	Enabled bool              `json:"enabled"`
}

// ConfigStore persists operator-approved local MCP server definitions inside the workspace.
type ConfigStore struct {
	mu   sync.RWMutex
	path string
}

// NewConfigStore returns a store rooted at <WorkspaceDir>/mcp_servers.json.
func NewConfigStore(customPath string) *ConfigStore {
	target := strings.TrimSpace(customPath)
	if target == "" {
		base := strings.TrimSpace(security.WorkspaceDir)
		if base == "" {
			base = "./vgt_workspace"
		}
		target = filepath.Join(base, "mcp_servers.json")
	}
	return &ConfigStore{path: target}
}

// ValidateServerConfig enforces strict naming, non-shell command hygiene, and safe args.
func ValidateServerConfig(cfg ServerConfig) (ServerConfig, error) {
	cfg.ID = strings.ToLower(strings.TrimSpace(cfg.ID))
	cfg.Name = strings.TrimSpace(cfg.Name)
	cfg.Command = strings.TrimSpace(cfg.Command)
	cfg.WorkDir = strings.TrimSpace(cfg.WorkDir)

	if !validServerIDPattern.MatchString(cfg.ID) {
		return ServerConfig{}, errors.New("invalid MCP server id: use 2-40 chars matching ^[a-z0-9][a-z0-9_-]*$")
	}
	if cfg.Name == "" {
		cfg.Name = cfg.ID
	}
	if cfg.Command == "" || shellMetaPattern.MatchString(cfg.Command) {
		return ServerConfig{}, errors.New("invalid MCP command")
	}
	baseCmd := strings.ToLower(filepath.Base(cfg.Command))
	switch baseCmd {
	case "cmd", "cmd.exe", "powershell", "powershell.exe", "pwsh", "sh", "bash", "zsh":
		return ServerConfig{}, fmt.Errorf("shell interpreter %q is not allowed directly as an MCP server command", baseCmd)
	}
	for _, arg := range cfg.Args {
		if strings.ContainsRune(arg, '\x00') {
			return ServerConfig{}, errors.New("MCP argument contains NUL byte")
		}
	}
	if cfg.WorkDir != "" {
		canonical, err := security.CanonicalDir(cfg.WorkDir)
		if err != nil {
			return ServerConfig{}, fmt.Errorf("invalid work_dir: %w", err)
		}
		cfg.WorkDir = canonical
	}
	return cfg, nil
}

// ResolveExecutable resolves a validated operator command cleanly without a shell.
func ResolveExecutable(command string) (string, error) {
	if filepath.IsAbs(command) {
		clean := filepath.Clean(command)
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() {
			return "", fmt.Errorf("MCP executable not found: %s", clean)
		}
		return clean, nil
	}
	resolved, err := exec.LookPath(command)
	if err != nil {
		return "", fmt.Errorf("MCP executable %q not found on system PATH: %w", command, err)
	}
	return resolved, nil
}

func (s *ConfigStore) Load() ([]ServerConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return []ServerConfig{}, nil
		}
		return nil, err
	}
	var list []ServerConfig
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []ServerConfig{}
	}
	return list, nil
}

func (s *ConfigStore) Save(list []ServerConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0600)
}

func (s *ConfigStore) Upsert(cfg ServerConfig) ([]ServerConfig, error) {
	clean, err := ValidateServerConfig(cfg)
	if err != nil {
		return nil, err
	}
	list, err := s.Load()
	if err != nil {
		return nil, err
	}
	replaced := false
	for i := range list {
		if list[i].ID == clean.ID {
			list[i] = clean
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, clean)
	}
	if err := s.Save(list); err != nil {
		return nil, err
	}
	return list, nil
}

func (s *ConfigStore) Delete(id string) ([]ServerConfig, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	list, err := s.Load()
	if err != nil {
		return nil, err
	}
	filtered := make([]ServerConfig, 0, len(list))
	for _, item := range list {
		if item.ID != id {
			filtered = append(filtered, item)
		}
	}
	if err := s.Save(filtered); err != nil {
		return nil, err
	}
	return filtered, nil
}
