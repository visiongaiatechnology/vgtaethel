package agent

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

func newRunID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "run_" + hex.EncodeToString(raw[:]), nil
}

func cloneRun(run AgentRun) AgentRun {
	copyRun := run
	copyRun.Steps = append([]RunStep(nil), run.Steps...)
	copyRun.Trace = append([]RunTrace(nil), run.Trace...)
	copyRun.DeadLetters = append([]DeadLetter(nil), run.DeadLetters...)
	copyRun.Compensations = append([]CompensationRecord(nil), run.Compensations...)
	for index := range copyRun.Compensations {
		copyRun.Compensations[index].ToolArgs = append(json.RawMessage(nil), run.Compensations[index].ToolArgs...)
	}
	copyRun.Continuity.ExpectedEffects = append([]string(nil), run.Continuity.ExpectedEffects...)
	copyRun.Continuity.Evidence = append([]RunEvidence(nil), run.Continuity.Evidence...)
	for i := range copyRun.Steps {
		copyRun.Steps[i].ToolArgs = append(json.RawMessage(nil), run.Steps[i].ToolArgs...)
		copyRun.Steps[i].OutputSchema = append(json.RawMessage(nil), run.Steps[i].OutputSchema...)
		copyRun.Steps[i].CompensationArgs = append(json.RawMessage(nil), run.Steps[i].CompensationArgs...)
	}
	copyRun.AgentMessages = make([]json.RawMessage, len(run.AgentMessages))
	for i := range run.AgentMessages {
		copyRun.AgentMessages[i] = append(json.RawMessage(nil), run.AgentMessages[i]...)
	}
	return copyRun
}

func appendRunTrace(trace []RunTrace, event, detail, stepID string) []RunTrace {
	sequence := uint64(1)
	if len(trace) > 0 {
		sequence = trace[len(trace)-1].Sequence + 1
	}
	trace = append(trace, RunTrace{Sequence: sequence, Timestamp: time.Now().UTC(), Event: event, Detail: ClampRunDetail(detail), StepID: stepID})
	return trace
}

func ClampRunDetail(detail string) string {
	detail = strings.TrimSpace(detail)
	if len([]rune(detail)) > 6000 {
		return string([]rune(detail)[:6000]) + "…"
	}
	return detail
}

// durableAgentMessages bounds the conversation that is written to disk.
//
// The model receives a compacted window (compactAgentContext), but the durable
// history used to store the raw session. Every turn then re-serialised all of it,
// several times: a coding session that reads source files accumulated megabytes of
// tool results within a few dozen turns, and each write paid a deep clone, a full
// marshal and a full rewrite of the engine file. That is what made a long VGT Code
// run slow down and eventually stall.
//
// The retained window is exactly the window the model works from, so persisting it
// changes nothing about the agent's behaviour while making the write cost
// independent of how long the session has been running.
func durableAgentMessages(run AgentRun, messages []json.RawMessage) []json.RawMessage {
	compacted := compactAgentContext(run, messages)
	detached := make([]json.RawMessage, len(compacted))
	for index := range compacted {
		detached[index] = append(json.RawMessage(nil), compacted[index]...)
	}
	return detached
}
func stepIdempotencyKey(step RunStep) string {
	payload := string(step.Kind) + "\x00" + strings.TrimSpace(step.ToolName) + "\x00" + string(step.ToolArgs) + "\x00" + strings.TrimSpace(step.Title)
	digest := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(digest[:])
}

func stepCheckpointHash(step RunStep) string {
	payload := step.ID + "\x00" + step.IdempotencyKey + "\x00" + step.Result + "\x00" + step.EvidenceBefore + "\x00" + step.EvidenceAfter
	digest := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(digest[:])
}
