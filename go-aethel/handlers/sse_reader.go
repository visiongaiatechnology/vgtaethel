// STATUS: DIAMANT VGT SUPREME
package handlers

// INCREMENTAL SSE LINE READER
//
// The chat transport used to accumulate the provider stream in a strings.Builder
// and re-split the entire buffer on every 4 KiB read. A provider-native tool call
// carries its arguments as ONE SSE line: writing a source file means that single
// line holds the whole file. For a 500 KiB write the reader copied the growing
// buffer ~125 times — roughly 31 MiB of allocation churn — and the cost grows
// quadratically, so a large write could stall or exhaust memory. An unterminated
// line was never bounded at all.
//
// This reader keeps only the unterminated tail and moves it with copy() instead
// of re-allocating. Compaction is deferred to the next push, because the lines a
// push returns are slices of the pending buffer: moving bytes during the same
// call would corrupt them. That contract — the returned slices are valid until
// the next push — is what makes the reader allocation-free per byte.

import (
	"bytes"
	"fmt"
)

// maximumSSELineBytes bounds one unterminated SSE line. A real provider frame is
// far below this; the limit exists so a malformed or hostile stream ends with an
// explicit error instead of unbounded memory growth.
const maximumSSELineBytes = 32 << 20

// sseLineReader reassembles newline-delimited frames from arbitrarily chunked
// reads.
//
// The returned line slices alias the internal buffer and are only valid until the
// next push. Callers must consume them immediately, which the transport loop does.
type sseLineReader struct {
	pending  []byte
	consumed int
}

// push appends one chunk and returns every line it completed, without their
// trailing newline. A returned error is terminal for the stream.
func (r *sseLineReader) push(chunk []byte) ([][]byte, error) {
	// Drop the prefix consumed by the previous call. No line from that call is
	// referenced any more, so this move cannot corrupt anything.
	if r.consumed > 0 {
		tail := len(r.pending) - r.consumed
		copy(r.pending, r.pending[r.consumed:])
		r.pending = r.pending[:tail]
		r.consumed = 0
		// A completed large frame leaves a disproportionately large backing
		// array behind. Release it so one big write does not pin memory for the
		// rest of the stream.
		if cap(r.pending) > 1<<20 && len(r.pending) < cap(r.pending)/4 {
			r.pending = append([]byte(nil), r.pending...)
		}
	}
	if len(chunk) > 0 {
		r.pending = append(r.pending, chunk...)
	}

	var lines [][]byte
	start := 0
	for {
		index := bytes.IndexByte(r.pending[start:], '\n')
		if index < 0 {
			break
		}
		end := start + index
		lines = append(lines, r.pending[start:end])
		start = end + 1
	}
	r.consumed = start

	if len(r.pending)-r.consumed > maximumSSELineBytes {
		return lines, fmt.Errorf("provider stream exceeded the maximum single-line size of %d bytes", maximumSSELineBytes)
	}
	return lines, nil
}

// pendingBytes reports the size of the unterminated tail, for diagnostics.
func (r *sseLineReader) pendingBytes() int {
	return len(r.pending) - r.consumed
}
