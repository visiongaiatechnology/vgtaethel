// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/command_router.go
// Purpose: Central Sphere command plane (SPH-014).
//
// One deterministic action, one registration. Before this, "create a document" existed as an
// HTTP handler, an agent tool, a frontend function and a sidecar prompt, each with its own
// validation and its own idea of the defaults. A command registers the action once, names the
// capability it needs, states whether it mutates, and every caller dispatches the same thing.

package sphere

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors a caller must distinguish: an unknown command is a client mistake, a missing
// parameter is a bad request, and a failed command is a backend problem. They used to be one
// string in one response, which made the UI unable to say which of the three happened.
var (
	ErrUnknownCommand   = errors.New("sphere: unknown command")
	ErrCommandParameter = errors.New("sphere: command parameter missing")
	ErrCommandFailed    = errors.New("sphere: command execution failed")
)

// CommandParam describes one parameter so a UI can render a field and a dispatcher can
// reject a request before it reaches the engine.
type CommandParam struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required"`
	Default     string `json:"default,omitempty"`
}

// Command is one registered, deterministic Sphere action.
type Command struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	AppID       string `json:"app_id,omitempty"`
	// Capability is the authority a caller needs. It is mandatory: a command with an empty
	// capability would be an implicitly allowed action, which is exactly the default-allow
	// hole SPH-201 forbids. The router carries the capability; the agent-tool layer is the
	// component that enforces it, and this plane is the operator-local UI surface.
	Capability string                                                               `json:"capability"`
	ReadOnly   bool                                                                 `json:"read_only"`
	Params     []CommandParam                                                       `json:"params,omitempty"`
	Execute    func(ctx context.Context, req CommandRequest) (CommandResult, error) `json:"-"`
}

// CommandRequest is one dispatch. Actor names who asked; the operator UI sends "OPERATOR",
// the agent layer sends its tool actor, and the event log keeps the value.
type CommandRequest struct {
	CommandID     string            `json:"command_id"`
	Actor         string            `json:"actor,omitempty"`
	Params        map[string]string `json:"params,omitempty"`
	CorrelationID string            `json:"correlation_id,omitempty"`
}

// CommandResult is what a command returns. ObjectID and AppID are what lets a caller open the
// thing that was just created instead of guessing where it went.
type CommandResult struct {
	Status    string                 `json:"status"`
	CommandID string                 `json:"command_id"`
	ObjectID  string                 `json:"object_id,omitempty"`
	AppID     string                 `json:"app_id,omitempty"`
	Message   string                 `json:"message,omitempty"`
	Data      map[string]interface{} `json:"data,omitempty"`
}

// CommandRouter holds the registered commands.
type CommandRouter struct {
	mu       sync.RWMutex
	commands map[string]Command
}

// NewCommandRouter returns an empty router.
func NewCommandRouter() *CommandRouter {
	return &CommandRouter{commands: make(map[string]Command)}
}

// Register adds a command. Duplicate IDs are refused rather than overwritten: a second
// registration silently replacing the first is how a debugging shim outlives the real action.
func (r *CommandRouter) Register(command Command) error {
	if strings.TrimSpace(command.ID) == "" {
		return errors.New("sphere: command ID is required")
	}
	if strings.TrimSpace(command.Title) == "" {
		return fmt.Errorf("sphere: command %q has no title", command.ID)
	}
	if strings.TrimSpace(command.Capability) == "" {
		return fmt.Errorf("sphere: command %q has no capability", command.ID)
	}
	if command.Execute == nil {
		return fmt.Errorf("sphere: command %q has no executor", command.ID)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.commands[command.ID]; exists {
		return fmt.Errorf("sphere: command %q is already registered", command.ID)
	}
	r.commands[command.ID] = command
	return nil
}

// Lookup returns a registered command by ID.
func (r *CommandRouter) Lookup(id string) (Command, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	command, exists := r.commands[id]
	return command, exists
}

// List returns every command sorted by app and then ID, so a palette can render a stable
// order instead of a map order that changes between page loads.
func (r *CommandRouter) List() []Command {
	r.mu.RLock()
	defer r.mu.RUnlock()
	commands := make([]Command, 0, len(r.commands))
	for _, command := range r.commands {
		commands = append(commands, command)
	}
	sort.Slice(commands, func(i, j int) bool {
		if commands[i].AppID != commands[j].AppID {
			return commands[i].AppID < commands[j].AppID
		}
		return commands[i].ID < commands[j].ID
	})
	return commands
}

// Len returns the number of registered commands.
func (r *CommandRouter) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.commands)
}

// Dispatch validates and executes one command.
//
// Defaults are applied here rather than in each executor, so the same request from the UI, the
// agent and the sidecar produces the same call. An executor error is wrapped, not swallowed:
// the caller must be able to tell a rejected command from a stored one.
func (r *CommandRouter) Dispatch(ctx context.Context, req CommandRequest) (CommandResult, error) {
	command, exists := r.Lookup(strings.TrimSpace(req.CommandID))
	if !exists {
		return CommandResult{}, fmt.Errorf("%w: %q", ErrUnknownCommand, req.CommandID)
	}

	params := make(map[string]string, len(command.Params))
	for key, value := range req.Params {
		params[key] = value
	}
	for _, param := range command.Params {
		if strings.TrimSpace(params[param.Name]) == "" {
			if param.Default != "" {
				params[param.Name] = param.Default
			}
		}
		if param.Required && strings.TrimSpace(params[param.Name]) == "" {
			return CommandResult{}, fmt.Errorf("%w: %q", ErrCommandParameter, param.Name)
		}
	}
	req.Params = params

	result, err := command.Execute(ctx, req)
	if err != nil {
		return CommandResult{}, fmt.Errorf("%w: %v", ErrCommandFailed, err)
	}
	if result.CommandID == "" {
		result.CommandID = command.ID
	}
	if result.Status == "" {
		result.Status = "ok"
	}
	if result.AppID == "" {
		result.AppID = command.AppID
	}
	return result, nil
}
