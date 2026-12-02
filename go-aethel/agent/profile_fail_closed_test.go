package agent

import (
	"testing"

	"go-aethel/security"
)

// VGT-100 FIND-002, agent side: an empty capability must not waive the profile boundary.
func TestProfileDoesNotAllowUnclassifiedCapability(t *testing.T) {
	profile := defaultAgentProfiles()["operator"]
	if profileAllows(profile, "") {
		t.Fatal("an empty capability was allowed by the operator profile")
	}
	if !profileAllows(profile, security.CapFsRead) {
		t.Fatal("the operator profile no longer allows a capability it should hold")
	}
}
