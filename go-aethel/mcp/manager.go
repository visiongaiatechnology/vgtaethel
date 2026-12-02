// STATUS: DIAMANT VGT SUPREME
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"go-aethel/security"
	"go-aethel/skills"
)

var nonSafeToolChars = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// ServerStatus reports configuration and runtime discovery state for one MCP server.
type ServerStatus struct {
	Config    ServerConfig `json:"config"`
	Connected bool         `json:"connected"`
	ToolCount int          `json:"tool_count"`
	Tools     []string     `json:"tools,omitempty"`
	LastError string       `json:"last_error,omitempty"`
}

type managedServer struct {
	client *Client
	tools  []string
	err    string
}

// Manager coordinates operator-configured MCP servers and registers their tools
// into Aethel's SkillRegistry under high-risk security gating.
type Manager struct {
	mu       sync.RWMutex
	store    *ConfigStore
	registry *skills.SkillRegistry
	servers  map[string]*managedServer
}

func NewManager(store *ConfigStore, registry *skills.SkillRegistry) *Manager {
	if store == nil {
		store = NewConfigStore("")
	}
	return &Manager{
		store:    store,
		registry: registry,
		servers:  make(map[string]*managedServer),
	}
}

func sanitizeToolSegment(s string) string {
	out := nonSafeToolChars.ReplaceAllString(strings.TrimSpace(s), "_")
	out = strings.Trim(out, "_-")
	if out == "" {
		return "tool"
	}
	return out
}

func (m *Manager) skillPrefix(serverID string) string {
	return "mcp_" + sanitizeToolSegment(serverID) + "__"
}

// SyncAll disconnects disabled/removed servers and connects all enabled MCP servers.
func (m *Manager) SyncAll(ctx context.Context) error {
	configs, err := m.store.Load()
	if err != nil {
		return err
	}
	desired := make(map[string]ServerConfig, len(configs))
	for _, cfg := range configs {
		desired[cfg.ID] = cfg
	}

	m.mu.Lock()
	for id := range m.servers {
		if cfg, ok := desired[id]; !ok || !cfg.Enabled {
			m.disconnectLocked(id)
		}
	}
	m.mu.Unlock()

	for _, cfg := range configs {
		if cfg.Enabled {
			_ = m.connectServer(ctx, cfg)
		}
	}
	return nil
}

func (m *Manager) connectServer(ctx context.Context, cfg ServerConfig) error {
	m.mu.Lock()
	m.disconnectLocked(cfg.ID)
	m.mu.Unlock()

	client, err := StartClient(ctx, cfg)
	if err != nil {
		m.mu.Lock()
		m.servers[cfg.ID] = &managedServer{err: err.Error()}
		m.mu.Unlock()
		return err
	}

	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	descs, err := client.ListTools(listCtx)
	if err != nil {
		_ = client.Close()
		m.mu.Lock()
		m.servers[cfg.ID] = &managedServer{err: err.Error()}
		m.mu.Unlock()
		return err
	}

	registeredNames := make([]string, 0, len(descs))
	prefix := m.skillPrefix(cfg.ID)
	for _, desc := range descs {
		if strings.TrimSpace(desc.Name) == "" {
			continue
		}
		skillName := prefix + sanitizeToolSegment(desc.Name)
		if len(skillName) > 64 {
			skillName = skillName[:64]
		}
		params := desc.InputSchema
		if params == nil {
			params = map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
		}
		if _, hasType := params["type"]; !hasType {
			params["type"] = "object"
		}
		if m.registry != nil {
			m.registry.Register(&mcpToolSkill{
				skillName:   skillName,
				mcpToolName: desc.Name,
				serverName:  cfg.Name,
				description: desc.Description,
				parameters:  params,
				client:      client,
			})
		}
		registeredNames = append(registeredNames, skillName)
	}

	m.mu.Lock()
	m.servers[cfg.ID] = &managedServer{
		client: client,
		tools:  registeredNames,
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) disconnectLocked(serverID string) {
	if m.registry != nil {
		m.registry.UnregisterPrefix(m.skillPrefix(serverID))
	}
	if entry, ok := m.servers[serverID]; ok {
		if entry.client != nil {
			_ = entry.client.Close()
		}
		delete(m.servers, serverID)
	}
}

// UpsertAndSync saves an MCP server config and immediately reconciles live tools.
func (m *Manager) UpsertAndSync(ctx context.Context, cfg ServerConfig) ([]ServerStatus, error) {
	if _, err := m.store.Upsert(cfg); err != nil {
		return nil, err
	}
	_ = m.SyncAll(ctx)
	return m.Statuses()
}

// DeleteAndSync removes an MCP server config and tears down its client and registered tools.
func (m *Manager) DeleteAndSync(id string) ([]ServerStatus, error) {
	if _, err := m.store.Delete(id); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.disconnectLocked(strings.ToLower(strings.TrimSpace(id)))
	m.mu.Unlock()
	return m.Statuses()
}

// Close terminates all active MCP subprocesses cleanly.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.servers {
		m.disconnectLocked(id)
	}
}

// Statuses returns merged persisted configs with live runtime tool state.
func (m *Manager) Statuses() ([]ServerStatus, error) {
	configs, err := m.store.Load()
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ServerStatus, 0, len(configs))
	for _, cfg := range configs {
		st := ServerStatus{Config: cfg}
		if live, ok := m.servers[cfg.ID]; ok {
			st.Connected = live.client != nil
			st.Tools = append([]string(nil), live.tools...)
			st.ToolCount = len(live.tools)
			st.LastError = live.err
		}
		out = append(out, st)
	}
	return out, nil
}

type mcpToolSkill struct {
	skillName   string
	mcpToolName string
	serverName  string
	description string
	parameters  map[string]interface{}
	client      *Client
}

func (s *mcpToolSkill) Name() string { return s.skillName }
func (s *mcpToolSkill) Description() string {
	return fmt.Sprintf("[MCP:%s] %s", s.serverName, s.description)
}
func (s *mcpToolSkill) Parameters() map[string]interface{} { return s.parameters }
func (s *mcpToolSkill) RiskLevel() security.RiskLevel      { return security.RiskHigh }
func (s *mcpToolSkill) Execute(args json.RawMessage) (string, error) {
	if s.client == nil {
		return "", fmt.Errorf("MCP server %q is not connected", s.serverName)
	}
	return s.client.CallTool(context.Background(), s.mcpToolName, args)
}
