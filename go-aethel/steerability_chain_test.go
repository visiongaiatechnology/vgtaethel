// STATUS: DIAMANT VGT SUPREME
package main

// CAN THE OPERATOR ACTUALLY STEER WHAT THEY ASKED FOR?
//
// The operator's requirement was that the chat can control everything inside Aethel:
// Global Watch, Sphere, SHADOW OSINT and the rest. That is a chain with four links, and
// every one of them can break silently:
//
//	the operator's words  →  a profile  →  a capability  →  a tool that exists
//
// A tool can be registered but unknown to the model; a profile can be chosen that does
// not hold the capability its own mandatory effects require; a capability can be held but
// map to nothing.
//
// The second link is where this file found a real defect. The catalog turns the intent
// "halte diese Beobachtung fest" into the mandatory effect global_watch_observe, which
// needs intelligence.write. Global Watch questions resolved to global_watch_operator,
// which is deliberately read-only — so the request was routed to a profile structurally
// unable to satisfy it, and the run could not complete. That is precisely the operator's
// "the task stops half-done".
//
// The fix is general rather than Global-Watch-specific: the resolver now checks that the
// chosen profile holds every capability its mandatory effects require, and falls back to
// the cross-domain runtime when it does not.
//
// Note what these tests do NOT assert: that a read-only profile can reach write tools. It
// must not, and one case below asserts exactly that. Steerability and least privilege are
// both requirements, and satisfying one by breaking the other would be worthless.

import (
	"strings"
	"testing"

	"go-aethel/agent"
	"go-aethel/security"
)

// steerableSurface is one thing the operator expects to control from the chat.
type steerableSurface struct {
	name string
	// request is what the chat receives when the operator asks for this surface.
	request agent.ChatAgentStartRequest
	// toolPrefix selects the tools that implement the surface.
	toolPrefix string
	// expectProfile pins the resolution, so a routing change is visible rather than silent.
	expectProfile string
	// requiredTools must be reachable by the resolved profile.
	requiredTools []string
	// forbiddenTools must NOT be reachable, proving least privilege survives.
	forbiddenTools []string
}

func steerableSurfaces() []steerableSurface {
	return []steerableSurface{
		{
			name:          "Global Watch lesen",
			request:       agent.ChatAgentStartRequest{Objective: "Zeig mir die globale Lage im Global Watch"},
			toolPrefix:    "global_watch_",
			expectProfile: "global_watch_operator",
			requiredTools: []string{"global_watch_nexus_context", "global_watch_time_window", "global_watch_open_report"},
			// The read-only situational profile must not gain write authority.
			forbiddenTools: []string{"global_watch_observe", "global_watch_schedule_briefing"},
		},
		{
			name:          "Global Watch Beobachtung festhalten",
			request:       agent.ChatAgentStartRequest{Objective: "Global Watch Beobachtung festhalten"},
			toolPrefix:    "global_watch_",
			requiredTools: []string{"global_watch_observe"},
		},
		{
			name:          "Global Watch Briefing planen",
			request:       agent.ChatAgentStartRequest{Objective: "Global Watch tägliches briefing"},
			toolPrefix:    "global_watch_",
			requiredTools: []string{"global_watch_schedule_briefing"},
		},
		{
			name:          "Sphere",
			request:       agent.ChatAgentStartRequest{Objective: "Ordne die Dokumente", SphereActive: true},
			toolPrefix:    "sphere_",
			expectProfile: "sphere_workspace",
		},
		{
			name:          "SHADOW OSINT",
			request:       agent.ChatAgentStartRequest{Objective: "Starte eine Shadow OSINT Recherche"},
			toolPrefix:    "shadow_",
			expectProfile: "aethel_runtime",
			requiredTools: []string{"shadow_osint_read", "shadow_osint_collect", "shadow_osint_analyze"},
		},
		{
			name:          "VGT Code",
			request:       agent.ChatAgentStartRequest{Objective: "Repariere den Parser", Mode: "vgt_code"},
			toolPrefix:    "fs_",
			expectProfile: "developer",
		},
		{
			name:          "Live-Operator",
			request:       agent.ChatAgentStartRequest{Objective: "Öffne die Seite", LiveOperatorActive: true},
			toolPrefix:    "web_browser",
			expectProfile: "browser_operator",
		},
	}
}

// surfaceTools returns the registered tools belonging to a surface.
func surfaceTools(t *testing.T, prefix string) []string {
	t.Helper()
	matched := []string{}
	for _, name := range registeredToolNames(t) {
		if strings.HasPrefix(name, prefix) {
			matched = append(matched, name)
		}
	}
	return matched
}

// TestTheOperatorCanSteerEveryNamedSurface walks the chain for each surface: does the
// profile the chat picks hold the capability the surface's tools need?
func TestTheOperatorCanSteerEveryNamedSurface(t *testing.T) {
	_ = composedRegistry(t)
	guard := security.NewSecurityGuard()

	for _, surface := range steerableSurfaces() {
		t.Run(surface.name, func(t *testing.T) {
			profile := agent.ResolveChatAgentProfile(surface.request)
			if surface.expectProfile != "" && profile != surface.expectProfile {
				t.Fatalf("the request resolves to profile %q, want %q", profile, surface.expectProfile)
			}
			held := map[security.Capability]bool{}
			for _, capability := range agent.ProfileCapabilities(profile) {
				held[capability] = true
			}
			if len(held) == 0 {
				t.Fatalf("profile %q holds no capabilities", profile)
			}
			reachable := 0
			for _, name := range surfaceTools(t, surface.toolPrefix) {
				report := guard.Scan(name, `{}`)
				if report.Capability == "" || held[report.Capability] {
					reachable++
				}
			}
			if reachable == 0 {
				t.Fatalf("profile %q can reach none of %s's tools, so the surface cannot be steered",
					profile, surface.name)
			}

			// Every tool this request actually requires must be reachable.
			for _, required := range surface.requiredTools {
				report := guard.Scan(required, `{}`)
				if report.Capability == "" {
					continue
				}
				if !held[report.Capability] {
					t.Errorf("the request requires %s, but profile %q does not hold %s — "+
						"the run cannot satisfy its own mandatory effect",
						required, profile, report.Capability)
				}
			}
			// And least privilege must survive: a read-only surface stays read-only.
			for _, forbidden := range surface.forbiddenTools {
				report := guard.Scan(forbidden, `{}`)
				if report.Capability == "" {
					continue
				}
				if held[report.Capability] {
					t.Errorf("profile %q holds %s, so it can reach %s — the read-only surface "+
						"gained write authority", profile, report.Capability, forbidden)
				}
			}
			t.Logf("%s → profile %s (%d tools reachable)", surface.name, profile, reachable)
		})
	}
}

// TestTheResolverNeverPicksAProfileThatCannotSatisfyItsOwnEffects is the general
// invariant behind the Global Watch fix, over a corpus of real operator sentences.
func TestTheResolverNeverPicksAProfileThatCannotSatisfyItsOwnEffects(t *testing.T) {
	guard := security.NewSecurityGuard()
	objectives := []agent.ChatAgentStartRequest{
		{Objective: "Zeig mir die globale Lage im Global Watch"},
		{Objective: "Global Watch Beobachtung festhalten"},
		{Objective: "Global Watch tägliches briefing"},
		{Objective: "Welche Naturgefahren gibt es gerade?"},
		{Objective: "Starte eine Shadow OSINT Recherche"},
		{Objective: "Analysiere die Lage in Europa"},
		{Objective: "Schreibe ein Skript zur Auswertung"},
		{Objective: "Prüfe den Fall und erfasse die Evidenz"},
		{Objective: "Ordne die Dokumente", SphereActive: true},
		{Objective: "Repariere den Parser", Mode: "vgt_code"},
		{Objective: "Was ist im Markt los?"},
	}
	checked := 0
	for _, request := range objectives {
		profile := agent.ResolveChatAgentProfile(request)
		held := map[security.Capability]bool{}
		for _, capability := range agent.ProfileCapabilities(profile) {
			held[capability] = true
		}
		for _, effect := range agent.CapabilityEffects(request.Objective, request.SphereActive) {
			report := guard.Scan(effect, `{}`)
			if report.Capability == "" {
				continue
			}
			checked++
			if !held[report.Capability] {
				t.Errorf("%q resolves to profile %q, which cannot execute its mandatory effect %s "+
					"(needs %s); the run would stop without completing the task",
					request.Objective, profile, effect, report.Capability)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no mandatory effect was checked, so this test proves nothing")
	}
	t.Logf("checked %d mandatory effects across %d objectives", checked, len(objectives))
}

// TestEverySurfaceMatchedAtLeastOneTool keeps the walk above from becoming vacuous.
func TestEverySurfaceMatchedAtLeastOneTool(t *testing.T) {
	for _, surface := range steerableSurfaces() {
		if len(surfaceTools(t, surface.toolPrefix)) == 0 {
			t.Errorf("surface %q uses the tool prefix %q, which matches no registered tool; "+
				"the steerability check for it proves nothing", surface.name, surface.toolPrefix)
		}
	}
}

// TestEveryNamedToolIsRegistered fails when a case names a tool that does not exist,
// which would silently weaken the assertion it belongs to.
func TestEveryNamedToolIsRegistered(t *testing.T) {
	registered := map[string]bool{}
	for _, name := range registeredToolNames(t) {
		registered[name] = true
	}
	for _, surface := range steerableSurfaces() {
		for _, tool := range append(append([]string{}, surface.requiredTools...), surface.forbiddenTools...) {
			if !registered[tool] {
				t.Errorf("surface %q names %q, which is not a registered tool", surface.name, tool)
			}
		}
	}
}

// TestEverySurfaceResolvesToAProfileThatExists fails when the resolution names a profile
// the catalog does not define, which would leave the run without an authority boundary.
func TestEverySurfaceResolvesToAProfileThatExists(t *testing.T) {
	known := map[string]bool{}
	for profileID := range agent.ProfileBaselines() {
		known[profileID] = true
	}
	if len(known) == 0 {
		t.Fatal("no profiles are defined, so this check is meaningless")
	}
	for _, surface := range steerableSurfaces() {
		profile := agent.ResolveChatAgentProfile(surface.request)
		if !known[profile] {
			t.Errorf("surface %q resolves to profile %q, which is not defined", surface.name, profile)
		}
	}
}

// TestTheNamedSurfacesAreTaughtToTheModel asserts the model is told these tools exist.
// A tool the agent has never heard of is a tool the operator cannot reach, however
// correctly it is registered and permitted.
func TestTheNamedSurfacesAreTaughtToTheModel(t *testing.T) {
	catalogued := map[string]bool{}
	for _, name := range agent.CatalogTools() {
		catalogued[name] = true
	}
	if len(catalogued) == 0 {
		t.Fatal("the capability catalog is empty, so the model is told about no tools")
	}
	for _, surface := range steerableSurfaces() {
		described, total := 0, 0
		for _, name := range surfaceTools(t, surface.toolPrefix) {
			total++
			if catalogued[name] {
				described++
			}
		}
		if described == 0 {
			t.Errorf("no tool of surface %q appears in the capability catalog, so the agent "+
				"is never told it can steer %s", surface.name, surface.name)
		}
		t.Logf("%s: %d of %d tools described to the model", surface.name, described, total)
	}
}

// TestTheSteerabilityChainUsesTheRealRegistry proves the tool list is the composed
// kernel surface, not a stub, so the result speaks about the shipped application.
func TestTheSteerabilityChainUsesTheRealRegistry(t *testing.T) {
	registry := composedRegistry(t)
	names := registeredToolNames(t)
	if registry == nil {
		t.Fatal("the composed registry is nil")
	}
	if len(names) < 50 {
		t.Fatalf("the composed registry exposes only %d tools; the surface is not the real one", len(names))
	}
	for _, required := range []string{"global_watch_observe", "shadow_osint_read", "sphere_manage_plan"} {
		if _, exists := registry.Get(required); !exists {
			t.Errorf("%s is not registered, so that surface cannot be steered", required)
		}
	}
}
