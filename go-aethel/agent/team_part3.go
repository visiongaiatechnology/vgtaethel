package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Save writes the team state crash-safely: temporary file, flush, rename.
//
// A half-written team file would be read back as a team that lost its workers, so
// the write is atomic rather than in place.
func (t *Team) Save(path string) error {
	t.mu.Lock()
	state := teamState{
		Version:   teamStateVersion,
		LeadRunID: t.leadRunID,
		SavedAt:   time.Now().UTC(),
		Disposed:  t.disposed,
	}
	for _, name := range t.order {
		if teammate, exists := t.teammates[name]; exists {
			state.Teammates = append(state.Teammates, *teammate)
		}
	}
	for _, id := range t.mailOrder {
		if message, exists := t.mailbox[id]; exists {
			state.Messages = append(state.Messages, *message)
		}
	}
	for _, id := range t.taskOrder {
		if task, exists := t.tasks[id]; exists {
			state.Tasks = append(state.Tasks, *task)
		}
	}
	t.mu.Unlock()

	encoded, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("team: state could not be encoded: %w", err)
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return fmt.Errorf("team: state directory could not be created: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".team-*.tmp")
	if err != nil {
		return fmt.Errorf("team: temporary state file could not be created: %w", err)
	}
	temporaryName := temporary.Name()
	defer func() {
		// Best effort: if the rename succeeded this file no longer exists.
		_ = os.Remove(temporaryName)
	}()

	if _, err := temporary.Write(encoded); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("team: state could not be written: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("team: state could not be flushed: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("team: state file could not be closed: %w", err)
	}
	if err := os.Chmod(temporaryName, 0600); err != nil {
		return fmt.Errorf("team: state permissions could not be set: %w", err)
	}
	if err := os.Rename(temporaryName, path); err != nil {
		return fmt.Errorf("team: state could not be replaced atomically: %w", err)
	}
	return nil
}

// LoadTeam restores a team from disk.
//
// A state file from a newer version is refused rather than guessed at, because
// misreading it would silently lose workers the operator believes are running.
func LoadTeam(path string, cancelChildren func(runID string) error) (*Team, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("team: state could not be read: %w", err)
	}
	var state teamState
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("team: state is not readable: %w", err)
	}
	if state.Version > teamStateVersion {
		return nil, fmt.Errorf("team: state version %d is newer than this build understands", state.Version)
	}

	team := NewTeam(state.LeadRunID, cancelChildren)
	team.disposed = state.Disposed

	// Bounds are re-applied on load. The file is on disk and therefore untrusted:
	// a hand-edited or truncated state must not become unbounded memory.
	for _, teammate := range state.Teammates {
		if len(team.teammates) >= maxTeammates {
			break
		}
		if err := validateTeammateName(teammate.Name); err != nil {
			continue
		}
		if _, exists := team.teammates[teammate.Name]; exists {
			continue
		}
		copied := teammate
		team.teammates[copied.Name] = &copied
		team.order = append(team.order, copied.Name)
	}
	for _, message := range state.Messages {
		if len(team.mailbox) >= maxMailboxMessages {
			break
		}
		if strings.TrimSpace(message.ID) == "" {
			continue
		}
		copied := message
		if len([]rune(copied.Body)) > maxMessageBodyRunes {
			copied.Body = string([]rune(copied.Body)[:maxMessageBodyRunes])
		}
		team.mailbox[copied.ID] = &copied
		team.mailOrder = append(team.mailOrder, copied.ID)
	}
	for _, task := range state.Tasks {
		if len(team.tasks) >= maxBoardTasks {
			break
		}
		if strings.TrimSpace(task.ID) == "" {
			continue
		}
		copied := task
		if copied.Revision < 1 {
			copied.Revision = 1
		}
		team.tasks[copied.ID] = &copied
		team.taskOrder = append(team.taskOrder, copied.ID)
	}
	return team, nil
}

// ── rendering ──────────────────────────────────────────────────────────────

// RenderStatus produces the operator-facing summary. It is text rather than JSON
// because it is embedded in a model observation, where a compact table survives
// better than a serialized structure.
func (t *Team) RenderStatus() string {
	snapshot := t.Status()
	if len(snapshot.Teammates) == 0 && len(snapshot.Tasks) == 0 {
		return "TEAM_STATUS\nkeine Teammitglieder und keine Board-Aufgaben."
	}

	var builder strings.Builder
	builder.WriteString("TEAM_STATUS\n")
	fmt.Fprintf(&builder, "lead_run: %s\n", snapshot.LeadRunID)
	fmt.Fprintf(&builder, "teammates: %d", len(snapshot.Teammates))
	if snapshot.PendingMail > 0 {
		fmt.Fprintf(&builder, " | ungelesene Nachrichten: %d", snapshot.PendingMail)
	}
	builder.WriteString("\n")
	for _, teammate := range snapshot.Teammates {
		fmt.Fprintf(&builder, "  - %s [%s] profil=%s run=%s", teammate.Name, teammate.Status, teammate.ProfileID, teammate.RunID)
		if teammate.InterruptRequested {
			builder.WriteString(" UNTERBRECHUNG ANGEFORDERT")
		}
		if teammate.LastError != "" {
			fmt.Fprintf(&builder, " fehler=%s", teammate.LastError)
		}
		builder.WriteString("\n")
	}
	if len(snapshot.Tasks) > 0 {
		fmt.Fprintf(&builder, "board: %d Aufgaben\n", len(snapshot.Tasks))
		for _, task := range snapshot.Tasks {
			owner := task.Owner
			if owner == "" {
				owner = "niemand"
			}
			fmt.Fprintf(&builder, "  - %s [%s] rev=%d owner=%s %s\n",
				task.ID, task.Status, task.Revision, owner, task.Title)
			if len(task.DependsOn) > 0 {
				fmt.Fprintf(&builder, "      abhaengig von: %s\n", strings.Join(task.DependsOn, ", "))
			}
		}
	}
	return builder.String()
}
