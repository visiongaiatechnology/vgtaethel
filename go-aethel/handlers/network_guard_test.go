// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"os"
	"testing"

	"go-aethel/internal/testnet"
)

// TestMain installs the outbound network guard for the whole package.
//
// A handler can start an agent worker, and a worker posts to a provider. The guard
// refuses any host that is not the local machine, so a test that accidentally drives a
// real chat turn fails instead of being billed.
func TestMain(m *testing.M) {
	os.Exit(testnet.GuardMain(m))
}
