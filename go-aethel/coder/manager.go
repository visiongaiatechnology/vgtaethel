// STATUS: DIAMANT VGT SUPREME
package coder

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"go-aethel/agent"
	"go-aethel/security"
)

type Manager struct {
	mu       sync.RWMutex
	filePath string
	sessions map[string]CoderSession
	tracker  RepositoryTracker
	// Persistence is serialised separately from state so a sealed write never runs
	// while the session lock is held. Sync is driven by the VGT Code poll, so
	// holding the lock across the write made the session list unreadable for the
	// duration of every poll cycle.
	persistMu         sync.Mutex
	revision          uint64
	persistedRevision uint64
}

func NewManager(filePath string) *Manager {
	manager := &Manager{filePath: filePath, sessions: map[string]CoderSession{}, tracker: RepositoryTracker{}}
	_ = manager.load()
	return manager
}

func (manager *Manager) Create(projectRoot, request, workerModel, orchestratorModel string) (CoderSession, error) {
	request = strings.TrimSpace(request)
	if len([]rune(request)) < 3 || len([]rune(request)) > 8000 {
		return CoderSession{}, errors.New("coder request must contain between 3 and 8000 characters")
	}
	repositoryRoot, branch, mode := manager.tracker.InspectRoot(projectRoot)
	baselineChanges, baselineFiles, err := manager.tracker.CaptureBaseline(repositoryRoot, mode)
	if err != nil {
		return CoderSession{}, errors.New("coder baseline could not be captured")
	}
	id, err := newSessionID()
	if err != nil {
		return CoderSession{}, err
	}
	now := time.Now().UTC()
	session := CoderSession{
		SessionID: id, ProjectRoot: projectRoot, RepositoryRoot: repositoryRoot, ProjectName: filepathBase(projectRoot), Branch: branch,
		BaseBranch: detectBaseBranch(repositoryRoot), DiffMode: mode, WorkerModel: workerModel, OrchestratorModel: orchestratorModel,
		StartedAt: now, Status: StatusCreated, UserRequest: request, Events: []CoderEvent{}, ChangedFiles: []CoderChangedFile{}, WorktreeFiles: []CoderChangedFile{}, BranchFiles: []CoderChangedFile{},
		ValidationResults: []CoderValidationResult{}, Warnings: []string{}, BaselineChanges: baselineChanges, BaselineFiles: baselineFiles,
	}
	if mode != "GIT" {
		session.Warnings = append(session.Warnings, "DIFF MODE // FILESYSTEM FALLBACK")
	}
	session.Events = append(session.Events, CoderEvent{ID: id + "-event-1", SessionID: id, Timestamp: now, Type: "PLAN", Status: EventQueued, Title: "Coding session created", Summary: "Project boundary and baseline captured."})
	manager.mu.Lock()
	manager.sessions[id] = session
	data, revision, encodeErr := manager.encodeLocked()
	manager.mu.Unlock()
	if encodeErr != nil {
		return CoderSession{}, encodeErr
	}
	return cloneSession(session), manager.persist(data, revision)
}

func (manager *Manager) BindRun(sessionID, runID string) (CoderSession, error) {
	manager.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			manager.mu.Unlock()
		}
	}()
	session, ok := manager.sessions[sessionID]
	if !ok {
		return CoderSession{}, errors.New("coder session not found")
	}
	session.RunID = runID
	session.Status = StatusPlanning
	manager.sessions[sessionID] = session
	data, revision, encodeErr := manager.encodeLocked()
	if encodeErr != nil {
		return CoderSession{}, encodeErr
	}
	manager.mu.Unlock()
	unlocked = true
	if err := manager.persist(data, revision); err != nil {
		return CoderSession{}, err
	}
	return cloneSession(session), nil
}

func (manager *Manager) Sync(sessionID string, run agent.AgentRun) (CoderSession, error) {
	manager.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			manager.mu.Unlock()
		}
	}()
	session, ok := manager.sessions[sessionID]
	if !ok {
		return CoderSession{}, errors.New("coder session not found")
	}
	session.Status = mapRunStatus(run)
	session.LastActivityAt = latestRunActivity(run)
	session.CanCancel = !terminalStatus(session.Status)
	session.Health, session.HealthMessage = healthForRun(session, run)
	session.AgentSummary = run.FinalReport
	if run.CompletedAt != nil {
		finished := run.CompletedAt.UTC()
		session.FinishedAt = &finished
	}
	session.DurationMS = durationMilliseconds(session.StartedAt, session.FinishedAt)
	session.Events = eventsFromRun(session.SessionID, run)
	session.ValidationResults = validationsFromRun(run)
	session.Verification = verificationFromRun(run)
	shouldTrack := false
	if !terminalStatus(session.Status) {
		shouldTrack = time.Since(session.LastTrackedAt) >= 300*time.Millisecond
	} else if session.LastTrackedAt.IsZero() || (session.FinishedAt != nil && session.LastTrackedAt.Before(*session.FinishedAt)) {
		shouldTrack = true
	}
	if shouldTrack {
		worktree, worktreeErr := manager.tracker.Changes(session, "WORKTREE")
		agentFiles, agentErr := manager.tracker.Changes(session, "AGENT")
		branchFiles, branchErr := manager.tracker.Changes(session, "BRANCH")
		if worktreeErr == nil {
			session.WorktreeFiles = worktree
		}
		if agentErr == nil {
			session.ChangedFiles = agentFiles
		}
		if branchErr == nil {
			session.BranchFiles = branchFiles
		}
		if worktreeErr != nil || agentErr != nil {
			session.Warnings = appendUnique(session.Warnings, "Repository refresh temporarily unavailable.")
		}
		session.LastTrackedAt = time.Now().UTC()
	}
	session.Stats = statsForSession(session, run)
	manager.sessions[sessionID] = session
	// Sync runs on every VGT Code poll, so the sealed write must not run while the
	// session lock is held.
	data, revision, encodeErr := manager.encodeLocked()
	if encodeErr != nil {
		return CoderSession{}, encodeErr
	}
	manager.mu.Unlock()
	unlocked = true
	if err := manager.persist(data, revision); err != nil {
		return CoderSession{}, err
	}
	return cloneSession(session), nil
}

// healthForRun derives the operator-facing health indicator from the run
// liveness heartbeat. UpdatedAt only tracks durable state transitions, so a
// long provider inference would otherwise be reported as stalled.
func healthForRun(session CoderSession, run agent.AgentRun) (string, string) {
	if terminalStatus(session.Status) {
		return "TERMINAL", string(session.Status)
	}
	age := time.Since(latestRunActivity(run))
	if age >= 90*time.Second {
		return "STALLED", fmt.Sprintf("KEIN HEARTBEAT · %ds · WATCHDOG AKTIV", int(age.Seconds()))
	}
	if age >= 30*time.Second {
		return "QUIET", fmt.Sprintf("MODELL ARBEITET · %ds", int(age.Seconds()))
	}
	return "HEALTHY", "LIVE · HEARTBEAT OK"
}

// latestRunActivity returns the newest liveness signal of a run. The durable
// state marker alone understates activity during a long provider turn.
func latestRunActivity(run agent.AgentRun) time.Time {
	newest := run.UpdatedAt.UTC()
	if run.HeartbeatAt.After(newest) {
		newest = run.HeartbeatAt.UTC()
	}
	return newest
}

func (manager *Manager) Get(sessionID string) (CoderSession, bool) {
	manager.mu.RLock()
	defer manager.mu.RUnlock()
	session, ok := manager.sessions[sessionID]
	return cloneSession(session), ok
}

func (manager *Manager) List(limit int) []CoderSession {
	manager.mu.RLock()
	defer manager.mu.RUnlock()
	if limit < 1 || limit > 200 {
		limit = 50
	}
	result := make([]CoderSession, 0, len(manager.sessions))
	for _, session := range manager.sessions {
		result = append(result, PublicSession(session))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].StartedAt.After(result[j].StartedAt) })
	if len(result) > limit {
		result = result[:limit]
	}
	return result
}

// PublicSession removes internal repository baselines before transport to the UI.
func PublicSession(session CoderSession) CoderSession {
	result := cloneSession(session)
	result.BaselineChanges = nil
	result.BaselineFiles = nil
	return result
}

func (manager *Manager) Diff(sessionID, path, scope string) (CoderDiff, error) {
	session, ok := manager.Get(sessionID)
	if !ok {
		return CoderDiff{}, errors.New("coder session not found")
	}
	return manager.tracker.Diff(session, path, scope)
}

func (manager *Manager) MarkFailed(sessionID, reason string) {
	manager.mu.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			manager.mu.Unlock()
		}
	}()
	session, ok := manager.sessions[sessionID]
	if !ok {
		return
	}
	now := time.Now().UTC()
	session.Status = StatusFailed
	session.FinishedAt = &now
	session.DurationMS = durationMilliseconds(session.StartedAt, session.FinishedAt)
	session.Warnings = appendUnique(session.Warnings, clamp(reason, 500))
	manager.sessions[sessionID] = session
	data, revision, encodeErr := manager.encodeLocked()
	if encodeErr == nil {
		manager.mu.Unlock()
		unlocked = true
		_ = manager.persist(data, revision)
	}
}

func (manager *Manager) load() error {
	data, _, err := security.ReadSealedFile(manager.filePath)
	if errors.Is(err, osErrNotExist()) {
		return nil
	}
	if err != nil {
		return err
	}
	var sessions []CoderSession
	if err := json.Unmarshal(data, &sessions); err != nil {
		return err
	}
	for _, session := range sessions {
		if session.SessionID != "" {
			manager.sessions[session.SessionID] = session
		}
	}
	return nil
}

// saveLocked persists the session list while the caller holds the store lock. It
// keeps the original contract for callers that are not converted yet.
func (manager *Manager) saveLocked() error {
	data, revision, err := manager.encodeLocked()
	if err != nil {
		return err
	}
	return manager.persist(data, revision)
}

// encodeLocked serialises every session and stamps it with the next revision. The
// caller must hold the store lock; no I/O happens here.
func (manager *Manager) encodeLocked() ([]byte, uint64, error) {
	sessions := make([]CoderSession, 0, len(manager.sessions))
	for _, session := range manager.sessions {
		sessions = append(sessions, session)
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].StartedAt.After(sessions[j].StartedAt) })
	data, err := json.Marshal(sessions)
	if err != nil {
		return nil, 0, err
	}
	manager.revision++
	return data, manager.revision, nil
}

// persist writes an encoded snapshot without the store lock, ordered by revision so
// a snapshot that arrives late cannot overwrite a newer one.
func (manager *Manager) persist(data []byte, revision uint64) error {
	manager.persistMu.Lock()
	defer manager.persistMu.Unlock()
	if revision <= manager.persistedRevision {
		return nil
	}
	if err := security.WriteSealedFile(manager.filePath, data); err != nil {
		return err
	}
	manager.persistedRevision = revision
	return nil
}

func terminalStatus(status SessionStatus) bool {
	return status == StatusCompleted || status == StatusFailed || status == StatusCancelled
}

func durationMilliseconds(start time.Time, finish *time.Time) int64 {
	end := time.Now().UTC()
	if finish != nil {
		end = finish.UTC()
	}
	return max64(0, end.Sub(start).Milliseconds())
}

func cloneSession(session CoderSession) CoderSession {
	data, _ := json.Marshal(session)
	var clone CoderSession
	_ = json.Unmarshal(data, &clone)
	return clone
}

func newSessionID() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return "coder_" + hex.EncodeToString(raw), nil
}

func filepathBase(path string) string {
	path = strings.TrimRight(strings.ReplaceAll(path, "\\", "/"), "/")
	if index := strings.LastIndex(path, "/"); index >= 0 {
		return path[index+1:]
	}
	return path
}

func appendUnique(items []string, value string) []string {
	for _, item := range items {
		if item == value {
			return items
		}
	}
	return append(items, value)
}

func clamp(value string, maximum int) string {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > maximum {
		return string([]rune(value)[:maximum]) + "…"
	}
	return value
}

func max64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}

// osErrNotExist keeps errors.Is semantics without exposing storage details.
func osErrNotExist() error { return os.ErrNotExist }
