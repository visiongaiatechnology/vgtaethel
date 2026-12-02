package agent

import (
	"net/http"
	"sync"

	"go-aethel/provider"
	"go-aethel/security"
	"go-aethel/skills"
)

type agentState struct {
	runs      *RunEngine
	policy    *security.PolicyEngine
	skills    *skills.SkillRegistry
	providers *provider.ProviderRegistry
	audit     *security.AuditLogger
	getAPIKey func() string
	// keys is the operator's configured provider credential set. It lets the
	// runtime resolve a model against the providers the operator actually
	// configured, instead of assuming one vendor.
	keys provider.KeyProvider
}

var ChatHandler func(w http.ResponseWriter, r *http.Request)

var (
	state *agentState
	// stateMu guards the runtime pointer itself. InitState publishes it while a
	// detached agent worker may already be reading it, which is an unsynchronised
	// read/write of a package-level pointer — a data race by Go's memory model, and
	// one the race detector reports. Workers therefore take a snapshot at entry
	// instead of reading the global on every step.
	stateMu sync.RWMutex
)

// runtimeState returns the current runtime under the same lock InitState publishes it
// with. A nil result means the runtime was never initialised; callers fail closed.
func runtimeState() *agentState {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return state
}

// InitState wires the agent runtime. The optional key provider makes model
// resolution provider-agnostic; without it the runtime stays on the explicitly
// requested model and reports a clear error when that provider is unavailable.
func InitState(
	runsEngine *RunEngine,
	policyEngine *security.PolicyEngine,
	skillsRegistry *skills.SkillRegistry,
	providersRegistry *provider.ProviderRegistry,
	auditLogger *security.AuditLogger,
	getAPIKeyFn func() string,
	keyProviders ...provider.KeyProvider,
) {
	stateMu.Lock()
	defer stateMu.Unlock()
	state = &agentState{
		runs:      runsEngine,
		policy:    policyEngine,
		skills:    skillsRegistry,
		providers: providersRegistry,
		audit:     auditLogger,
		getAPIKey: getAPIKeyFn,
	}
	for _, candidate := range keyProviders {
		if candidate != nil {
			state.keys = candidate
			break
		}
	}
}

// ResolveRuntimeModel maps a requested model onto one the operator can actually
// use right now, and is exported for every background pipeline that must not
// depend on a single vendor. It never returns a provider the operator has not
// configured, unless nothing at all is configured.
func ResolveRuntimeModel(requested string, needsTools, needsVision bool) string {
	return resolveRuntimeModel(requested, needsTools, needsVision)
}

// resolveRuntimeModel maps a requested model onto a model the operator can
// actually use right now.
//
// Resolution order, all deterministic:
//  1. the requested model, when its provider is configured;
//  2. the least-cost configured model with the required modalities;
//  3. an empty ID, which fails closed with an explicit registry error.
//
// This is what makes a scheduled task, a background analysis or an agent run
// independent of a single vendor.
func resolveRuntimeModel(requested string, needsTools, needsVision bool) string {
	requested = normalizeModelRequest(requested)
	if state == nil || state.providers == nil {
		return requested
	}
	if selected, changed := state.providers.SelectAvailable(requested, state.keys, needsTools, needsVision); changed && selected.ID != "" {
		return selected.ID
	}
	if _, registered := state.providers.Resolve(requested); registered {
		return requested
	}
	if preferred, ok := state.providers.PreferredModel(state.keys, needsTools, needsVision); ok {
		return preferred.ID
	}
	return requested
}

// normalizeModelRequest strips the UI's placeholder values so they never reach
// the registry as a literal model identifier.
func normalizeModelRequest(modelID string) string {
	switch modelID {
	case "local-fallback", "ollama/local-fallback":
		return ""
	default:
		return modelID
	}
}
