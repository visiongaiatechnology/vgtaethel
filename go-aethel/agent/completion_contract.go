package agent

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// ────────────────────────────────────────────────────────────────────
// DETERMINISTIC COMPLETION CONTRACT
//
// An agent run may only complete when the assistant answer is a real result.
// Intermediate status text, promises of future work, abandoned tool markup and
// unverified success claims are rejected and returned to the model as a
// continuation instruction. Every detector in this file is pure: it reads the
// durable run state and the assistant text and returns a reason string. No
// detector performs I/O, mutates state or spends provider tokens.
// ────────────────────────────────────────────────────────────────────

// abandonedToolMarkupSignals are provider dialects that must never appear in a
// final answer. They indicate an unparsed tool envelope, not a result.
var abandonedToolMarkupSignals = []string{
	"<tool_console", "</tool_console", "<tool_call", "<invoke ", "<function_calls>",
	"[[tool_delta]]", "[[tool_commit]]",
}

// genericCompletionClaims are unbacked success statements that carry no result.
var genericCompletionClaims = []string{
	"die geplante sequenz wurde vollständig ausgeführt",
	"die geplante sequenz wurde vollstaendig ausgefuehrt",
	"the planned sequence was fully executed",
	"aufgabe wurde erfolgreich abgeschlossen",
	"die aufgabe wurde erfolgreich abgeschlossen",
	"task completed successfully",
	"alles erledigt.",
	"all done.",
}

// futureWorkOpeners mark text that announces upcoming work from a first-person
// perspective. They only count as interim when the answer is short and contains
// no result evidence, which keeps genuinely structured final reports intact.
var futureWorkOpeners = []string{
	"ich werde ", "ich werde nun", "ich beginne", "ich starte nun", "ich starte mit",
	"ich schaue mir", "ich schaue nun", "ich prüfe nun", "ich pruefe nun",
	"ich analysiere nun", "ich lese nun", "ich öffne nun", "ich oeffne nun",
	"ich führe nun", "ich fuehre nun", "ich kümmere mich", "ich kuemmere mich",
	"ich bin dabei", "ich arbeite daran", "ich setze nun", "ich erstelle nun",
	"zunächst werde ich", "zunaechst werde ich", "als nächstes werde ich", "als naechstes werde ich",
	"als nächstes", "als naechstes", "nun werde ich", "jetzt werde ich",
	"lass mich", "let me ", "i will now", "i'll now", "i am going to", "i'm going to",
	"next, i will", "next i will", "i am about to", "i'm about to",
	"einen moment", "einen augenblick", "moment bitte", "give me a moment", "one moment",
	"working on it", "in progress", "wird nun ausgeführt", "wird nun ausgefuehrt",
	"wird jetzt ausgeführt", "wird jetzt ausgefuehrt", "folgt in kürze", "folgt in kuerze",
}

// resultEvidenceSignals mark a text that already contains an observable
// outcome. They are deliberately outcome signals and not object nouns:
// "die Datei pruefen" is still a promise, while "die Datei wurde geprueft" is a
// result. A broad noun list would make the interim detector blind.
var resultEvidenceSignals = []string{
	"erledigt", "abgeschlossen", "fertig", "geändert", "geaendert", "geschrieben",
	"erstellt", "geprüft", "geprueft", "aktualisiert", "gespeichert", "gelöscht", "geloescht",
	"ergebnis", "result:", "status:", "zusammenfassung", "summary",
	"fehlgeschlagen", "failed", "risiko", "risk", "empfehlung", "recommendation",
	"keine änderung", "keine aenderung", "unverändert", "unveraendert",
}

var (
	enumeratedPlanPattern = regexp.MustCompile(`(?m)^\s*(\d+[.)]|[-*])\s+\S`)
	trailingColonPattern  = regexp.MustCompile(`[:：]\s*$`)
)

// interimLongAnswerRunes is the length from which a structured answer is
// treated as a delivered result even if it mentions next steps. It keeps the
// interim detector precise: it must never reject a real report.
const interimLongAnswerRunes = 900

// repositoryEvidenceTools are the verified tool effects that prove a coding run
// actually inspected the authorized repository before claiming a result.
var repositoryEvidenceTools = map[string]bool{
	"fs_list_dir":             true,
	"fs_read_file":            true,
	"code_cartography":        true,
	"sys_exec_cmd":            true,
	"fs_write_file":           true,
	"fs_replace_file_content": true,
}

// agentCompletionRejection returns a non-empty reason when the assistant answer
// must not be treated as the final report of the run.
func agentCompletionRejection(run AgentRun, text string) string {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return "The response was empty."
	}
	if abandonedToolMarkup := firstContained(clean, abandonedToolMarkupSignals); abandonedToolMarkup != "" {
		return "The response contained unparsed tool-call markup (" + abandonedToolMarkup + ") instead of an executed native tool call."
	}
	if isGenericCompletionClaim(clean) {
		return "The response was a generic completion claim without any verified result."
	}
	if missing := missingExecutionEffects(run); len(missing) > 0 {
		return "Missing verified tool effects: " + strings.Join(missing, ", ") + "."
	}
	if run.Mode == "vgt_code" && !runHasRepositoryEvidence(run) {
		return "The coding run produced no verified repository tool evidence. Inspect the authorized project root with a native tool call before reporting."
	}
	if run.Mode == "vgt_code" {
		if rejection := vgtCodeVerificationRejection(run); rejection != "" {
			return rejection
		}
	}
	if unresolved := unresolvedToolFaults(run); len(unresolved) > 0 && !acknowledgesFault(clean, unresolved) {
		return "Unresolved tool faults must be reported explicitly: " + strings.Join(unresolved, "; ") + "."
	}
	if isInterimAgentResponse(clean) {
		return "The response announced future work instead of delivering the result of the current objective."
	}
	return ""
}

// runHasRepositoryEvidence reports whether at least one durable tool step
// produced a verified repository observation.
func runHasRepositoryEvidence(run AgentRun) bool {
	for _, step := range run.Steps {
		if step.Status != StepVerified || step.Error != "" || strings.TrimSpace(step.Result) == "" {
			continue
		}
		if repositoryEvidenceTools[step.ToolName] {
			return true
		}
	}
	return false
}

// unresolvedToolFaults lists the tool names whose last durable observation was
// a self-healed fault. A final report must name them.
func unresolvedToolFaults(run AgentRun) []string {
	resolved := make(map[string]bool)
	unresolved := make([]string, 0, 4)
	seen := make(map[string]bool)
	for _, step := range run.Steps {
		if step.Kind != RunStepTool || strings.TrimSpace(step.ToolName) == "" {
			continue
		}
		if step.Error != "" {
			if !seen[step.ToolName] {
				seen[step.ToolName] = true
				unresolved = append(unresolved, step.ToolName)
			}
			resolved[step.ToolName] = false
			continue
		}
		resolved[step.ToolName] = true
	}
	result := make([]string, 0, len(unresolved))
	for _, name := range unresolved {
		if !resolved[name] {
			result = append(result, name)
		}
	}
	return result
}

// acknowledgesFault reports whether the answer names each unresolved tool.
func acknowledgesFault(text string, unresolved []string) bool {
	lower := strings.ToLower(text)
	for _, name := range unresolved {
		if !strings.Contains(lower, strings.ToLower(name)) {
			return false
		}
	}
	return true
}

// isGenericCompletionClaim detects a bare success sentence.
func isGenericCompletionClaim(text string) bool {
	clean := strings.ToLower(strings.TrimSpace(text))
	clean = strings.TrimRight(clean, ".!…")
	for _, phrase := range genericCompletionClaims {
		if clean == strings.TrimRight(phrase, ".!") {
			return true
		}
	}
	return false
}

// isInterimAgentResponse detects an intermediate status update that the model
// emitted instead of a result. The detector is intentionally conservative:
// it only fires on short answers that announce upcoming work and contain no
// observable outcome, so a structured final report is never rejected.
func isInterimAgentResponse(text string) bool {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return true
	}
	lower := strings.ToLower(clean)
	if containsAny(lower, futureWorkOpeners...) {
		if hasResultEvidence(lower) {
			return false
		}
		// A long, structured report is a delivered result even when it closes
		// with a recommendation for the next step. Only a short announcement is
		// an intermediate status.
		if len([]rune(clean)) >= interimLongAnswerRunes && strings.Count(clean, "\n") >= 3 {
			return false
		}
		return true
	}
	// A short answer that ends on a colon is an unfinished announcement such as
	// "Ich prüfe jetzt die folgenden Dateien:".
	if len([]rune(clean)) <= 400 && trailingColonPattern.MatchString(clean) {
		return true
	}
	// A short, purely enumerated plan without any outcome statement is an
	// intermediate plan, not a delivered result.
	if len([]rune(clean)) <= 700 && !hasResultEvidence(lower) {
		lines := strings.Split(clean, "\n")
		enumerated := len(enumeratedPlanPattern.FindAllString(clean, -1))
		if enumerated >= 2 && enumerated*3 >= len(lines)*2 {
			return true
		}
	}
	return false
}

// hasResultEvidence reports whether a text already carries an observable result.
func hasResultEvidence(lowerText string) bool {
	return containsAny(lowerText, resultEvidenceSignals...)
}

func firstContained(value string, candidates []string) string {
	lower := strings.ToLower(value)
	for _, candidate := range candidates {
		if strings.Contains(lower, candidate) {
			return candidate
		}
	}
	return ""
}

// ────────────────────────────────────────────────────────────────────
// VGT CODE VERIFICATION LOOP
//
// A coding run may change files, but it may not claim completion without a
// verification observation recorded after the last modification. The observation
// is derived deterministically from the durable RunStep records: no model claim,
// no wall clock and no filesystem access are involved, so the same run state
// always yields the same verdict. The operator surface (coder session) renders
// the identical observation, which keeps the contract and the UI in agreement.
// ────────────────────────────────────────────────────────────────────

// Verification observation statuses. They are part of the coder session payload,
// so the frontend and the tests use the same spelling.
const (
	VerificationNotRequired = "NOT_REQUIRED"
	VerificationUnverified  = "UNVERIFIED"
	VerificationPassed      = "PASSED"
	VerificationFailed      = "FAILED"
)

// vgtCodeMutationTools are the tools that persist a repository change. Verification
// is required after the last verified one; a healed duplicate write (StepVerified
// with a fault Error) is not a change and therefore does not reopen the gate.
var vgtCodeMutationTools = map[string]bool{
	"fs_write_file":           true,
	"fs_replace_file_content": true,
}

// VerificationObservation is the deterministic verification state of a run.
type VerificationObservation struct {
	// Required is true when the run persisted at least one repository change.
	Required bool
	// Observed is true when a build/test/vet step was recorded after the last change.
	Observed bool
	// Satisfied is true when the last verification observation was successful.
	Satisfied bool
	// Status is one of the Verification* constants.
	Status string
	// Command is the verification command that was run (or attempted).
	Command string
	// Output is the bounded tool result (success) or error (failure).
	Output string
	// StepID identifies the verification step the observation came from.
	StepID string
	// AfterStepID identifies the last repository mutation the observation follows.
	AfterStepID string
	// ObservedAt is the finish time of the verification step when recorded.
	ObservedAt time.Time
}

// ObserveRunVerification classifies a run's verification state from its durable
// steps. It is pure: it never mutates the run and never performs I/O.
func ObserveRunVerification(run AgentRun) VerificationObservation {
	observation := VerificationObservation{Status: VerificationNotRequired}
	if run.Mode != "vgt_code" {
		// The verification loop is a coding-run contract. A chat or research run
		// that happens to write a workspace file must not inherit it.
		return observation
	}
	lastMutation := -1
	for index, step := range run.Steps {
		if step.Kind == RunStepTool && vgtCodeMutationTools[step.ToolName] && step.Status == StepVerified && step.Error == "" && strings.TrimSpace(step.Result) != "" {
			lastMutation = index
		}
	}
	if lastMutation < 0 {
		return observation
	}
	observation.Required = true
	observation.Status = VerificationUnverified
	observation.AfterStepID = run.Steps[lastMutation].ID
	for index := lastMutation + 1; index < len(run.Steps); index++ {
		step := run.Steps[index]
		if step.Kind == RunStepVerification {
			if step.Status != StepVerified && step.Status != StepFailed {
				continue
			}
			observation.Observed = true
			observation.StepID = step.ID
			observation.Command = strings.TrimSpace(firstNonEmptyText(step.Title, step.Result))
			observation.Output = strings.TrimSpace(firstNonEmptyText(step.Error, step.Result))
			observation.ObservedAt = step.FinishedAt
			if step.Status == StepVerified && step.Error == "" {
				observation.Satisfied = true
				observation.Status = VerificationPassed
			} else {
				observation.Satisfied = false
				observation.Status = VerificationFailed
			}
			continue
		}
		if step.Kind != RunStepTool || step.ToolName != "sys_exec_cmd" {
			continue
		}
		command, isVerification := classifyVerificationCommand(step.ToolArgs)
		if !isVerification {
			continue
		}
		if step.Status != StepVerified && step.Status != StepFailed {
			continue
		}
		observation.Observed = true
		observation.StepID = step.ID
		observation.Command = command
		observation.Output = strings.TrimSpace(firstNonEmptyText(step.Error, step.Result))
		observation.ObservedAt = step.FinishedAt
		if step.Status == StepVerified && step.Error == "" {
			observation.Satisfied = true
			observation.Status = VerificationPassed
		} else {
			observation.Satisfied = false
			observation.Status = VerificationFailed
		}
	}
	return observation
}

// vgtCodeVerificationRejection returns the completion correction for a coding run
// that modified files without a subsequent verification observation.
func vgtCodeVerificationRejection(run AgentRun) string {
	observation := ObserveRunVerification(run)
	if !observation.Required || observation.Observed {
		return ""
	}
	return "The coding run changed repository files but recorded no verification step after the last edit. " +
		"Run build/test and report the exit status with sys_exec_cmd (for Go: go build ./... and go test ./... or go vet ./...) before claiming completion."
}

// classifyVerificationCommand reports whether a sys_exec_cmd invocation is a
// build/test/verify step and returns the bounded command text. Read-only commands
// (git status, rg, fs listings) are deliberately not verification: they prove
// nothing about whether the change compiles or the tests pass.
func classifyVerificationCommand(raw json.RawMessage) (string, bool) {
	var input struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &input) != nil {
		return "", false
	}
	command := strings.ToLower(strings.TrimSpace(input.Command))
	if command == "" {
		return "", false
	}
	lowered := make([]string, 0, len(input.Args))
	for _, arg := range input.Args {
		lowered = append(lowered, strings.ToLower(strings.TrimSpace(arg)))
	}
	text := command
	if len(lowered) > 0 {
		text += " " + strings.Join(lowered, " ")
	}
	first := firstPositionalArgument(lowered)
	contains := func(values ...string) bool { return containsOneOf(lowered, values) }
	switch command {
	case "go":
		return text, first == "build" || first == "test" || first == "vet"
	case "git", "rg", "where", "whoami", "tasklist":
		return text, false
	case "npm", "bun":
		return text, contains("test", "build", "lint", "typecheck", "check", "ci")
	case "node", "deno":
		return text, contains("--check", "--test", "--test-only", "test")
	case "python", "python3":
		if !contains("-m") {
			return text, false
		}
		return text, contains("pytest", "unittest", "compileall")
	case "pytest", "eslint", "ruff", "golangci-lint", "staticcheck", "tsc":
		return text, true
	case "cargo":
		return text, first == "build" || first == "test" || first == "check" || first == "clippy"
	case "dotnet":
		return text, first == "build" || first == "test"
	case "mvn", "gradle", "gradlew":
		return text, contains("test", "verify", "package", "compile")
	case "make":
		return text, first == "test" || first == "build" || first == "check" || first == "verify" || first == "ci"
	default:
		return text, false
	}
}

func firstPositionalArgument(args []string) string {
	for _, arg := range args {
		if arg == "" || strings.HasPrefix(arg, "-") {
			continue
		}
		return arg
	}
	return ""
}

func containsOneOf(values []string, candidates []string) bool {
	for _, value := range values {
		for _, candidate := range candidates {
			if value == candidate {
				return true
			}
		}
	}
	return false
}

func firstNonEmptyText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// invalidCompletionText preserves the historical contract of the runtime: an
// answer that only contains unparsed tool markup or a bare success claim is not
// a completion. It is a strict subset of agentCompletionRejection.
func invalidCompletionText(text string) bool {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return true
	}
	if firstContained(clean, abandonedToolMarkupSignals) != "" {
		return true
	}
	return isGenericCompletionClaim(clean)
}
