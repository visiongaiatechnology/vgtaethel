// STATUS: DIAMANT VGT SUPREME
package provider

import (
	"os"
	"testing"

	"go-aethel/internal/testnet"
)

// TestMain installs the outbound network guard for the whole package.
//
// This package owns the send path, so it is the one place where an accidental request
// would definitely be billed. The guard refuses any host that is not the local machine.
func TestMain(m *testing.M) {
	os.Exit(testnet.GuardMain(m))
}
