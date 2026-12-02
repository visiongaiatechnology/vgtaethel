//go:build race

package agent

import "time"

// readerStallBound under the race detector.
//
// Race instrumentation slows the in-lock encoding and sealed write by roughly an
// order of magnitude, so the same engine that stalls a reader for tens of
// milliseconds uninstrumented stalls it for well over a second here. The bound is
// raised so the race gate measures concurrency correctness rather than
// instrumentation overhead — but the amplification is itself the evidence for why
// persistence should move out of the state lock.
const readerStallBound = 6 * time.Second
