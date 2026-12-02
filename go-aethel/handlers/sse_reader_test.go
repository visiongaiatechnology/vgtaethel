// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestSSELineReaderReassemblesChunkedFrames(t *testing.T) {
	reader := &sseLineReader{}
	var lines []string
	for _, chunk := range []string{"data: one\n", "\ndata: tw", "o\n\ndata: three\n\n"} {
		completed, err := reader.push([]byte(chunk))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, line := range completed {
			lines = append(lines, string(line))
		}
	}
	want := []string{"data: one", "", "data: two", "", "data: three", ""}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("reassembly mismatch:\n got %q\nwant %q", lines, want)
	}
	if reader.pendingBytes() != 0 {
		t.Fatalf("the reader retained %d bytes after a terminated stream", reader.pendingBytes())
	}
}

func TestSSELineReaderKeepsAnUnterminatedTail(t *testing.T) {
	reader := &sseLineReader{}
	completed, err := reader.push([]byte("data: complete\n\ndata: par"))
	if err != nil {
		t.Fatal(err)
	}
	if len(completed) != 2 {
		t.Fatalf("expected two complete lines, got %q", completed)
	}
	if reader.pendingBytes() != len("data: par") {
		t.Fatalf("unexpected pending tail: %d bytes", reader.pendingBytes())
	}
	completed, err = reader.push([]byte("tial"))
	if err != nil {
		t.Fatal(err)
	}
	if len(completed) != 0 {
		t.Fatalf("a partial line was emitted early: %q", completed)
	}
	completed, err = reader.push([]byte("\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(completed) != 1 || string(completed[0]) != "data: partial" {
		t.Fatalf("the reassembled line is wrong: %q", completed)
	}
}

func TestSSELineReaderYieldsEveryLineOfOneByteChunks(t *testing.T) {
	reader := &sseLineReader{}
	stream := "data: a\n\ndata: bb\n\ndata: ccc\n\n"
	var lines []string
	for index := 0; index < len(stream); index++ {
		completed, err := reader.push([]byte{stream[index]})
		if err != nil {
			t.Fatalf("unexpected error at byte %d: %v", index, err)
		}
		for _, line := range completed {
			lines = append(lines, string(line))
		}
	}
	want := "data: a||data: bb||data: ccc|"
	if strings.Join(lines, "|") != want {
		t.Fatalf("byte-wise reassembly mismatch: %q", strings.Join(lines, "|"))
	}
}

// TestSSELineReaderHandlesALargeSingleLineWrite is the regression guard for the
// defect this reader replaced: a tool call carrying a whole source file is ONE
// SSE line, and the previous implementation re-copied the growing buffer on
// every read for quadratic cost. The payload is decoded afterwards to prove the
// file content survives byte-for-byte.
func TestSSELineReaderHandlesALargeSingleLineWrite(t *testing.T) {
	// A realistic fs_write_file argument: a multi-megabyte source body with
	// embedded newlines and escaped quotes, exactly as a provider streams it.
	body := strings.Repeat("func handler() error {\n\treturn nil\n}\n", 80000)
	arguments, err := json.Marshal(map[string]string{"path": "server/generated.go", "content": body})
	if err != nil {
		t.Fatal(err)
	}
	frame := "data: " + string(arguments) + "\n\n"
	if len(frame) < 2<<20 {
		t.Fatalf("the fixture is too small to be a regression guard: %d bytes", len(frame))
	}

	reader := &sseLineReader{}
	var lines []string
	// 4096-byte reads reproduce the original chunking.
	for offset := 0; offset < len(frame); offset += 4096 {
		end := offset + 4096
		if end > len(frame) {
			end = len(frame)
		}
		completed, pushErr := reader.push([]byte(frame[offset:end]))
		if pushErr != nil {
			t.Fatalf("a legitimate large frame was rejected at offset %d: %v", offset, pushErr)
		}
		for _, line := range completed {
			lines = append(lines, string(line))
		}
	}
	if len(lines) != 2 {
		t.Fatalf("expected the payload line and its terminator, got %d lines", len(lines))
	}
	if !strings.HasPrefix(lines[0], "data: ") {
		t.Fatalf("the frame prefix was corrupted: %q", lines[0][:min(24, len(lines[0]))])
	}
	var decoded map[string]string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[0], "data: ")), &decoded); err != nil {
		t.Fatalf("the streamed tool argument is no longer valid JSON: %v", err)
	}
	if decoded["path"] != "server/generated.go" || decoded["content"] != body {
		t.Fatalf("the streamed file body was corrupted: %d bytes vs %d", len(decoded["content"]), len(body))
	}
	if reader.pendingBytes() != 0 {
		t.Fatalf("the reader retained %d bytes after the frame", reader.pendingBytes())
	}
}

func TestSSELineReaderBoundsAnEndlessLine(t *testing.T) {
	reader := &sseLineReader{}
	chunk := bytes.Repeat([]byte("y"), 1<<20)
	var err error
	for attempt := 0; attempt <= maximumSSELineBytes/(1<<20); attempt++ {
		_, err = reader.push(chunk)
		if err != nil {
			break
		}
	}
	if err == nil {
		t.Fatal("an unterminated line was allowed to grow without limit")
	}
	if !strings.Contains(err.Error(), "maximum single-line size") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSSELineReaderReleasesTheLargeFrameBuffer(t *testing.T) {
	reader := &sseLineReader{}
	big := append([]byte("data: "), bytes.Repeat([]byte("z"), 2<<20)...)
	big = append(big, '\n')
	if _, err := reader.push(big); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.push([]byte("data: small\n")); err != nil {
		t.Fatal(err)
	}
	// After the big frame is consumed, the retained array must not keep a
	// multi-megabyte allocation alive for the rest of the stream.
	if capacity := cap(reader.pending); capacity > 1<<20 {
		t.Fatalf("the reader pinned a %d byte buffer after a large frame", capacity)
	}
}

func TestSSELineReaderIsEmptyForEmptyInput(t *testing.T) {
	reader := &sseLineReader{}
	completed, err := reader.push(nil)
	if err != nil || len(completed) != 0 || reader.pendingBytes() != 0 {
		t.Fatalf("empty input produced state: %q %v %d", completed, err, reader.pendingBytes())
	}
}

func TestSSELineReaderMatchesTheReferenceSplitter(t *testing.T) {
	stream := "data: [DONE]\n\ndata: {\"a\":1}\n\ndata: {\"b\":\n\"c\"}\n\n"
	reference := strings.Split(strings.TrimSuffix(stream, "\n"), "\n")

	reader := &sseLineReader{}
	var lines []string
	// Feed in deliberately awkward chunk sizes.
	for offset := 0; offset < len(stream); {
		end := offset + 7
		if end > len(stream) {
			end = len(stream)
		}
		completed, err := reader.push([]byte(stream[offset:end]))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range completed {
			lines = append(lines, string(line))
		}
		offset = end
	}
	if fmt.Sprint(lines) != fmt.Sprint(reference) {
		t.Fatalf("reader diverged from the reference splitter:\n got %q\nwant %q", lines, reference)
	}
}
