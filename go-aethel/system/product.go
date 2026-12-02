// STATUS: DIAMANT VGT SUPREME
package system

const (
	ProductName = "VGT AETHEL"
	// ProductDisplayVersion is the label the operator sees in the interface: the boot
	// screen, the release badge, the runtime disclosure. It is deliberately separate
	// from ProductVersion, which is the machine-readable identity reported by
	// GetVersion and the diagnostics export. The two move for different reasons — a
	// display label changes when the operator must recognise a build, a semantic
	// version changes when compatibility changes — and keeping them apart is what lets
	// a test assert that the interface never claims a version the backend does not
	// report.
	ProductDisplayVersion = "V5.0"
	ProductVersion        = "5.0.0-beta.1" // V5.0 · SOVEREIGN INTELLIGENCE BUILD
)
