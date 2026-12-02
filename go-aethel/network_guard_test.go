// STATUS: DIAMANT VGT SUPREME
package main

import (
	"os"
	"testing"

	"go-aethel/internal/testnet"
)

// TestMain installs the outbound network guard for the whole package.
//
// The composed orchestration tests drive the real registry, the real policy engine and
// the real run engine. If a step ever reached the model, it would reach a real, billable
// endpoint. The guard refuses any host that is not the local machine.
func TestMain(m *testing.M) {
	os.Exit(testnet.GuardMain(m))
}
