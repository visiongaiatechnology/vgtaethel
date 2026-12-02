// STATUS: DIAMANT VGT SUPREME
package agent

import (
	"os"
	"testing"

	"go-aethel/internal/testnet"
)

// TestMain installs the outbound network guard for the whole package.
//
// The chat pipeline in this package posts to a provider client, which posts to a real
// billable endpoint. Nothing here is supposed to make such a call; the guard makes the
// accident fail instead of being invoiced.
func TestMain(m *testing.M) {
	os.Exit(testnet.GuardMain(m))
}
