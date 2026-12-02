// STATUS: DIAMANT VGT SUPREME
package agent

// THE TOOL LIST IS A PROMISE
//
// Round 26 found that the capability contract advertised routes the run's profile could
// not execute. The prompt told the model about a tool, the policy refused the call, and a
// capability denial fails the run by design — so the task stopped half-done. That is the
// operator's original complaint, reproduced.
//
// The capability contract is prose. The tool list is the machine-readable half of the
// same promise: it is what the model is offered as callable. It is assembled from the
// objective's required effects and matched routes plus the profile baseline — and the
// first two are computed without regard to the profile. If either contributes a tool the
// profile cannot execute, the model is handed a button that fails the run when pressed.
//
// These tests check the machine-readable half against the same authority boundary.

import (
	"sort"
	"strings"
	"testing"

	"go-aethel/security"
)

// allowlistObjectives is the corpus of operator sentences the tool list is checked
// against. It mixes read and write intents across the surfaces the operator named.
func allowlistObjectives() []AgentRun {
	return []AgentRun{
		{Objective: "Zeig mir die globale Lage im Global Watch"},
		{Objective: "Global Watch Beobachtung festhalten"},
		{Objective: "Global Watch tägliches briefing"},
		{Objective: "Welche Naturgefahren gibt es gerade?"},
		{Objective: "Starte eine Shadow OSINT Recherche"},
		{Objective: "Analysiere die Lage in Europa"},
		{Objective: "Schreibe ein Skript zur Auswertung"},
		{Objective: "Prüfe den Fall und erfasse die Evidenz"},
		{Objective: "Ordne die Dokumente", SphereActive: true},
		{Objective: "Repariere den Parser"},
		{Objective: "Was ist im Markt los?"},
		{Objective: "Fasse die Lage zusammen"},
		{Objective: "Welche Quellen sind gerade gesund?"},
		{Objective: "Erstelle einen Bericht zur Region"},
	}
}

// profileCanExecuteTool reports whether the profile holds the capability a tool needs.
// A tool with no capability mapping is gated by its risk level instead and is not a
// capability question.
func profileCanExecuteTool(profileID, tool string) (bool, security.Capability) {
	needed := effectCapabilityGuard.Scan(tool, "{}").Capability
	if needed == "" {
		return true, ""
	}
	for _, capability := range ProfileCapabilities(profileID) {
		if capability == needed {
			return true, needed
		}
	}
	return false, needed
}

// TestTheToolListOffersNothingTheProfileCannotExecute is the invariant.
func TestTheToolListOffersNothingTheProfileCannotExecute(t *testing.T) {
	checked := 0
	violations := map[string][]string{}
	for _, base := range allowlistObjectives() {
		profileID := ResolveChatAgentProfile(ChatAgentStartRequest{
			Objective: base.Objective, SphereActive: base.SphereActive,
		})
		run := AgentRun{Objective: base.Objective, SphereActive: base.SphereActive, ProfileID: profileID}
		for _, tool := range toolAllowlistForRun(run) {
			checked++
			if allowed, capability := profileCanExecuteTool(profileID, tool); !allowed {
				key := profileID + " ← " + base.Objective
				violations[key] = append(violations[key], tool+" needs "+string(capability))
			}
		}
	}
	if checked == 0 {
		t.Fatal("no tool was checked, so this test proves nothing")
	}
	keys := make([]string, 0, len(violations))
	for key := range violations {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		t.Errorf("the tool list offers tools the resolved profile cannot execute, so the model "+
			"is shown a call that fails the run when it is made:\n  %s\n    %s",
			key, strings.Join(violations[key], "\n    "))
	}
	t.Logf("checked %d offered tools across %d objectives", checked, len(allowlistObjectives()))
}

// TestTheProfileBaselineIsExecutableByItsOwnProfile checks the third contributor to the
// tool list on its own. The baseline is written by hand per profile, so it is the one
// most likely to drift from the capability set beside it.
func TestTheProfileBaselineIsExecutableByItsOwnProfile(t *testing.T) {
	profiles := defaultAgentProfiles()
	if len(profiles) == 0 {
		t.Fatal("no profiles are defined")
	}
	checked := 0
	for profileID := range profiles {
		baseline := profileToolBaseline(profileID)
		if len(baseline) == 0 {
			continue
		}
		for _, tool := range baseline {
			checked++
			if allowed, capability := profileCanExecuteTool(profileID, tool); !allowed {
				t.Errorf("profile %s lists %s in its own baseline but does not hold %s",
					profileID, tool, capability)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no baseline entry was checked, so this test proves nothing")
	}
	t.Logf("checked %d baseline entries across %d profiles", checked, len(profiles))
}

// TestTheRequiredEffectsAreExecutableByTheResolvedProfile checks the first contributor.
func TestTheRequiredEffectsAreExecutableByTheResolvedProfile(t *testing.T) {
	checked := 0
	for _, base := range allowlistObjectives() {
		profileID := ResolveChatAgentProfile(ChatAgentStartRequest{
			Objective: base.Objective, SphereActive: base.SphereActive,
		})
		run := AgentRun{Objective: base.Objective, SphereActive: base.SphereActive, ProfileID: profileID}
		for _, tool := range requiredExecutionEffects(run) {
			checked++
			if allowed, capability := profileCanExecuteTool(profileID, tool); !allowed {
				t.Errorf("objective %q requires %s, but the resolved profile %s does not hold %s",
					base.Objective, tool, profileID, capability)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no mandatory effect was checked, so this test proves nothing")
	}
	t.Logf("checked %d mandatory effects", checked)
}

// TestEveryObjectiveContributesANameThatIsNotBlank guards the list assembly against an
// entry that names nothing, which would offer the model an unusable slot.
func TestEveryObjectiveContributesANameThatIsNotBlank(t *testing.T) {
	checked := 0
	for _, base := range allowlistObjectives() {
		profileID := ResolveChatAgentProfile(ChatAgentStartRequest{
			Objective: base.Objective, SphereActive: base.SphereActive,
		})
		run := AgentRun{Objective: base.Objective, SphereActive: base.SphereActive, ProfileID: profileID}
		for _, tool := range toolAllowlistForRun(run) {
			checked++
			if strings.TrimSpace(tool) == "" {
				t.Errorf("objective %q contributes an empty tool name to the list the model sees",
					base.Objective)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no tool name was checked")
	}
}

// TestNoProfileAndObjectiveCombinationOffersAnUnexecutableTool is the invariant that
// covers the paths which bypass the resolver.
//
// ResolveChatAgentProfile guarantees that the chat's own runs are consistent, but a run
// can be created with an explicit profile: delegation builds a child run from the closed
// delegatable set with an objective derived from arbitrary model text, and a scheduled
// task carries whatever profile it was stored with. Those paths never consult the
// resolver, so the list has to be consistent on its own.
//
// This is the general form of the round-26 defect. If any profile and objective pair
// offers a tool the profile cannot execute, the model is shown a call that fails the run
// when it is made — which is the operator's "the task stops half-done".
func TestNoProfileAndObjectiveCombinationOffersAnUnexecutableTool(t *testing.T) {
	profiles := defaultAgentProfiles()
	if len(profiles) == 0 {
		t.Fatal("no profiles are defined")
	}
	checked, offending := 0, map[string][]string{}
	for profileID := range profiles {
		for _, base := range allowlistObjectives() {
			run := AgentRun{Objective: base.Objective, SphereActive: base.SphereActive, ProfileID: profileID}
			for _, tool := range toolAllowlistForRun(run) {
				checked++
				if allowed, capability := profileCanExecuteTool(profileID, tool); !allowed {
					key := profileID + " ← " + base.Objective
					offending[key] = append(offending[key], tool+" needs "+string(capability))
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no combination was checked, so this test proves nothing")
	}
	keys := make([]string, 0, len(offending))
	for key := range offending {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		t.Errorf("the tool list offers a call the profile cannot make, so a run created with "+
			"this pairing would stop when the model used it:\n  %s\n    %s",
			key, strings.Join(offending[key], "\n    "))
	}
	t.Logf("checked %d offered tools across %d profiles and %d objectives",
		checked, len(profiles), len(allowlistObjectives()))
}
