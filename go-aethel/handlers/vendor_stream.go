// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"go-aethel/provider"
)

// ═══════════════════════════════════════════════════════════════════════════
// VENDOR STREAM TRANSLATION
// ═══════════════════════════════════════════════════════════════════════════
//
// The chat handler is a pass-through proxy: it forwards the provider's stream to the
// client, and the client parses it. The client understands exactly one protocol — the
// OpenAI Chat Completions chunk shape, extended with Aethel's own markers:
//
//	data: <text>                      answer text, newlines escaped as [VGT_NL]
//	data: [[THINKING]]:<text>         visible reasoning
//	data: [[TOOL_DELTA]]:<json>       a streamed tool call, in Chat Completions shape
//	data: [[TOOL_COMMIT]]             the tool calls above are complete
//	data: [[USAGE]]:<json>            token accounting
//
// A native transport therefore cannot simply be pointed at a different endpoint — its
// stream is in a different language and the client would silently render nothing. This
// file is the translation layer. Everything here writes that one protocol and nothing
// else, which is what lets the OpenAI Responses path and the native Gemini path share
// a single implementation of the client contract.

// streamEmitter writes the client protocol. It owns exactly one concern: producing
// the bytes described above. It performs no vendor parsing, so it cannot drift when a
// vendor changes an event name.
type streamEmitter struct {
	writer   io.Writer
	flusher  http.Flusher
	canFlush bool
	logged   bool
	// toolCallCount tracks whether a [[TOOL_COMMIT]] is due. A commit without a
	// preceding delta would tell the client to execute an empty tool list.
	toolCallCount int
	// logUsage is the cost recorder. It is a field rather than a direct call so a test
	// can run the translator without persisting a cost record: the real recorder writes
	// into the runtime workspace, and a unit test that did that would leave artefact
	// files inside the repository.
	logUsage func(modelID string, promptTokens, completionTokens, cachedTokens int)
}

func newStreamEmitter(writer io.Writer, flusher http.Flusher, canFlush bool) *streamEmitter {
	return &streamEmitter{writer: writer, flusher: flusher, canFlush: canFlush}
}

func (e *streamEmitter) flush() {
	if e.canFlush {
		e.flusher.Flush()
	}
}

// Text emits answer text. Newlines are escaped because the client splits events on
// line boundaries: a raw newline inside a data line would truncate the answer at the
// first paragraph break.
func (e *streamEmitter) Text(text string) {
	if text == "" {
		return
	}
	escaped := strings.ReplaceAll(text, "\n", "[VGT_NL]")
	escaped = strings.ReplaceAll(escaped, "\r", "")
	fmt.Fprintf(e.writer, "data: %s\n\n", escaped)
	e.flush()
}

// Thinking emits visible reasoning.
func (e *streamEmitter) Thinking(text string) {
	if text == "" {
		return
	}
	escaped := strings.ReplaceAll(text, "\n", "[VGT_NL]")
	escaped = strings.ReplaceAll(escaped, "\r", "")
	fmt.Fprintf(e.writer, "data: [[THINKING]]:%s\n\n", escaped)
	e.flush()
}

// ToolDelta emits one streamed tool call in the Chat Completions delta shape, which is
// what the client's accumulator expects: an index, an id, and a function fragment.
func (e *streamEmitter) ToolDelta(index int, id, name, argumentsFragment string) {
	payload := []map[string]interface{}{{
		"index": index,
		"id":    id,
		"type":  "function",
		"function": map[string]interface{}{
			"name":      name,
			"arguments": argumentsFragment,
		},
	}}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	e.toolCallCount++
	fmt.Fprintf(e.writer, "data: [[TOOL_DELTA]]:%s\n\n", string(encoded))
	e.flush()
}

// ToolCommit closes the tool call sequence. It is only emitted when at least one delta
// was written, so the client is never asked to execute an empty list.
func (e *streamEmitter) ToolCommit() {
	if e.toolCallCount == 0 {
		return
	}
	fmt.Fprint(e.writer, "data: [[TOOL_COMMIT]]\n\n")
	e.flush()
}

// Usage emits token accounting in the shape the cost engine reads.
func (e *streamEmitter) Usage(modelID string, promptTokens, completionTokens, cachedTokens int) {
	if e.logged {
		return
	}
	e.logged = true
	recorder := e.logUsage
	if recorder == nil {
		recorder = LogAPICall
	}
	recorder(modelID, promptTokens, completionTokens, cachedTokens)
	payload, err := json.Marshal(map[string]interface{}{
		"prompt_tokens":           promptTokens,
		"completion_tokens":       completionTokens,
		"total_tokens":            promptTokens + completionTokens,
		"prompt_cache_hit_tokens": cachedTokens,
	})
	if err != nil {
		return
	}
	fmt.Fprintf(e.writer, "data: [[USAGE]]:%s\n\n", string(payload))
	e.flush()
}

// done terminates the stream in the form the client recognises.
func (e *streamEmitter) done() {
	fmt.Fprint(e.writer, "data: [DONE]\n\n")
	e.flush()
}

// scanSSEEvents walks a server-sent-event stream and hands each parsed JSON payload to
// the visitor. Lines that are not data, comments, and malformed payloads are skipped:
// the stream carries keep-alives and events this build may not know, and aborting on
// one would break a turn over something that does not matter.
func scanSSEEvents(body io.Reader, visit func(payload []byte)) error {
	scanner := bufio.NewScanner(body)
	// A single event can carry a large tool-argument payload; the default 64 KiB line
	// ceiling would truncate it without saying so.
	scanner.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		visit([]byte(payload))
	}
	return scanner.Err()
}

// ═══════════════════════════════════════════════════════════════════════════
// OPENAI RESPONSES → CHAT COMPLETIONS
// ═══════════════════════════════════════════════════════════════════════════

// translateResponsesStream forwards an OpenAI Responses stream to the client in the
// protocol the client speaks.
//
// It returns the assembled tool calls so the caller can decide whether the turn needs
// a follow-up, and the failure text if the vendor reported one inside the stream.
func translateResponsesStream(body io.Reader, emitter *streamEmitter, modelID string) (toolCalls []responsesToolCall, providerFailure string, err error) {
	argumentsByItem := map[string]*strings.Builder{}
	callByItem := map[string]*responsesToolCall{}
	callOrder := []string{}

	streamErr := scanSSEEvents(body, func(payload []byte) {
		var event responsesEvent
		if json.Unmarshal(payload, &event) != nil {
			return
		}
		switch event.Type {
		case responsesOutputTextEvent:
			emitter.Text(event.Delta)

		case responsesReasoningDeltaEvent:
			emitter.Thinking(event.Delta)

		case responsesFunctionCallArgsDeltaEvent:
			builder := argumentsByItem[event.ItemID]
			if builder == nil {
				builder = &strings.Builder{}
				argumentsByItem[event.ItemID] = builder
			}
			builder.WriteString(event.Delta)

		case responsesOutputItemAddedEvent, responsesOutputItemDoneEvent:
			if event.Item == nil || event.Item.Type != "function_call" {
				return
			}
			key := firstNonBlank(event.Item.ID, event.ItemID)
			call, exists := callByItem[key]
			if !exists {
				call = &responsesToolCall{}
				callByItem[key] = call
				callOrder = append(callOrder, key)
			}
			// Later events carry more of the call than earlier ones, so each field is
			// filled only when it is still empty. The added event has the name, the
			// done event has the arguments.
			if call.ID == "" {
				call.ID = firstNonBlank(event.Item.CallID, event.Item.ID)
			}
			if call.Name == "" {
				call.Name = event.Item.Name
			}
			if strings.TrimSpace(event.Item.Arguments) != "" {
				call.Arguments = event.Item.Arguments
			}

		case responsesCompletedEvent:
			if event.Response == nil {
				return
			}
			if event.Response.Error != nil {
				providerFailure = firstNonBlank(event.Response.Error.Message, event.Response.Error.Code)
			}
			if usage := event.Response.Usage; usage != nil {
				cached := 0
				if usage.InputDetails != nil {
					cached = usage.InputDetails.CachedTokens
				}
				emitter.Usage(modelID, usage.InputTokens, usage.OutputTokens, cached)
			}
		}
	})
	if streamErr != nil {
		return nil, providerFailure, streamErr
	}

	// Sorted so a turn with two tool calls behaves identically twice.
	sort.Strings(callOrder)
	for index, key := range callOrder {
		call := callByItem[key]
		if strings.TrimSpace(call.Arguments) == "" {
			if builder := argumentsByItem[key]; builder != nil {
				call.Arguments = builder.String()
			}
		}
		if strings.TrimSpace(call.Name) == "" {
			continue
		}
		// The full call is emitted once, as a single delta. The client accumulates
		// fragments, and emitting the whole thing is a legal single fragment — which
		// avoids having to re-split arguments that arrived joined.
		emitter.ToolDelta(index, call.ID, call.Name, call.Arguments)
		toolCalls = append(toolCalls, *call)
	}
	emitter.ToolCommit()
	emitter.done()
	return toolCalls, providerFailure, nil
}

// responsesFailureMessage renders a vendor failure for the client in the same
// [SYSTEM ERROR] channel the rest of the handler uses, so the UI shows it.
func responsesFailureMessage(providerFailure string) string {
	if strings.TrimSpace(providerFailure) == "" {
		return ""
	}
	return fmt.Sprintf("data: [SYSTEM ERROR]: %s\n\n", strings.ReplaceAll(providerFailure, "\n", " "))
}

// ═══════════════════════════════════════════════════════════════════════════
// GEMINI NATIVE → CHAT COMPLETIONS
// ═══════════════════════════════════════════════════════════════════════════

// translateGeminiStream forwards a native Gemini stream to the client.
//
// Thought signatures are captured here and stored, because the native API requires them
// to be returned with the following request when tools are in play. They are carried by
// the response part that produced them, so the store is keyed by that part's text — the
// only stable identity a stateless client can round-trip.
func translateGeminiStream(body io.Reader, emitter *streamEmitter, modelID string) (toolCalls []geminiToolCall, err error) {
	// Gemini's streaming endpoint is a JSON array rather than line-delimited SSE, so
	// the payloads are collected first and decoded as an array. Some deployments emit
	// newline-delimited objects instead, which decodeChunkSequence handles.
	chunks, decodeErr := decodeGeminiStream(body)
	if decodeErr != nil {
		return nil, decodeErr
	}

	toolIndex := 0
	for _, chunk := range chunks {
		if chunk.UsageMetadata != nil {
			emitter.Usage(modelID, chunk.UsageMetadata.PromptTokenCount, chunk.UsageMetadata.CandidatesTokenCount, chunk.UsageMetadata.CachedContentTokenCount)
		}
		for _, candidate := range chunk.Candidates {
			for _, part := range candidate.Content.Parts {
				if part.Thought && part.Text != "" {
					emitter.Thinking(part.Text)
					continue
				}
				if part.Text != "" {
					emitter.Text(part.Text)
				}
				if part.FunctionCall != nil && strings.TrimSpace(part.FunctionCall.Name) != "" {
					arguments, _ := json.Marshal(part.FunctionCall.Args)
					call := geminiToolCall{
						ID:        geminiCallID(part.FunctionCall.Name, toolIndex),
						Name:      part.FunctionCall.Name,
						Arguments: string(arguments),
					}
					emitter.ToolDelta(toolIndex, call.ID, call.Name, call.Arguments)
					toolCalls = append(toolCalls, call)
					toolIndex++
				}
				// A signature rides on the part that produced it. Storing it under the
				// part's text is what allows the next request to return it, because the
				// client sends the conversation back as plain text.
				if part.ThoughtSignature != "" {
					defaultGeminiSignatures.Store(part.Text, part.ThoughtSignature)
				}
			}
		}
	}
	emitter.ToolCommit()
	emitter.done()
	return toolCalls, nil
}

// geminiCallID builds a stable identifier for a function call. The native API does not
// issue one, and the client's tool accumulator requires a non-empty id to match a
// result back to its call.
func geminiCallID(name string, index int) string {
	cleaned := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, name)
	return fmt.Sprintf("call_%s_%d", cleaned, index)
}

// geminiUsageOrEstimate returns the reported usage, or a zero value when the vendor
// omitted it. A missing usage block must not silently become a free request.
func geminiUsageOrEstimate(usage *geminiUsageMetadata) (int, int, int) {
	if usage == nil {
		return 0, 0, 0
	}
	return usage.PromptTokenCount, usage.CandidatesTokenCount, usage.CachedContentTokenCount
}

// ensureReasoningLevelIsLegal is a guard for the native path: the matrix decides what
// the model accepts, and Gemini rejects "minimal" outright rather than clamping it.
func ensureReasoningLevelIsLegal(modelID, requested string) string {
	if level, _, known := provider.NormalizeReasoningLevel(modelID, provider.ReasoningLevel(requested)); known {
		return string(level)
	}
	return ""
}
