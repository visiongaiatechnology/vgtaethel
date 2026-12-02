//go:build !race

package agent

import "time"

// readerStallBound is the tolerated worst-case reader wait behind one engine
// write, measured without instrumentation.
//
// The engine currently persists while holding its state lock, so a reader that
// arrives during a write waits for it. The bound is generous enough to absorb
// scheduling noise on a loaded machine and tight enough to catch the write
// growing with the engine file, which is the regression that matters: the durable
// history is bounded (see durableAgentMessages) precisely to keep this small.
const readerStallBound = 750 * time.Millisecond
