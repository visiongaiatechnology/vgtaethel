package handlers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"go-aethel/provider"
)

// consumeResponsesStream reads the event stream and assembles the result.
//
// It is deliberately total: an unparseable event is skipped rather than aborting the
// turn, because the stream carries events this build may not know (rate-limit notices,
// keep-alives, future additions) and failing on an unknown event would break on a
// vendor update that changed nothing that matters.
func consumeResponsesStream(reader io.Reader, onDelta func(string)) (responsesStreamResult, error) {
	result := responsesStreamResult{}
	// Tool arguments arrive split across deltas keyed by item id, so the partial
	// strings are accumulated and only joined when the item completes. Concatenating
	// them onto the call directly would interleave two parallel calls.
	argumentsByItem := map[string]*strings.Builder{}
	callByItem := map[string]*responsesToolCall{}

	scanner := bufio.NewScanner(reader)
	// A single event can carry a large arguments payload; the default 64 KiB line
	// limit would truncate it silently.
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)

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

		var event responsesEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			continue
		}

		switch event.Type {
		case responsesOutputTextEvent:
			if event.Delta != "" {
				result.Text += event.Delta
				if onDelta != nil {
					onDelta(event.Delta)
				}
			}

		case responsesReasoningDeltaEvent:
			result.ReasoningText += event.Delta

		case responsesFunctionCallArgsDeltaEvent:
			builder := argumentsByItem[event.ItemID]
			if builder == nil {
				builder = &strings.Builder{}
				argumentsByItem[event.ItemID] = builder
			}
			builder.WriteString(event.Delta)

		case responsesOutputItemAddedEvent, responsesOutputItemDoneEvent:
			if event.Item == nil || event.Item.Type != "function_call" {
				continue
			}
			call := responsesToolCall{
				ID:        firstNonBlank(event.Item.CallID, event.Item.ID),
				Name:      event.Item.Name,
				Arguments: event.Item.Arguments,
			}
			// A completed item may carry the full arguments; if it does not, the
			// accumulated deltas are used. Both paths are real: the API sends the
			// finished string on the item when it was not streamed in pieces.
			if strings.TrimSpace(call.Arguments) == "" {
				if builder := argumentsByItem[firstNonBlank(event.Item.ID, event.ItemID)]; builder != nil {
					call.Arguments = builder.String()
				}
			}
			if strings.TrimSpace(call.Name) == "" {
				continue
			}
			callByItem[firstNonBlank(event.Item.ID, event.ItemID)] = &call

		case responsesCompletedEvent:
			if event.Response == nil {
				continue
			}
			result.ResponseID = event.Response.ID
			result.StopReason = event.Response.Status
			if event.Response.Error != nil {
				// The vendor reports a failure inside a completed event. Treating it as
				// success would persist an empty answer as if it were an answer.
				result.ProviderFailure = event.Response.Error.Message
				if result.ProviderFailure == "" {
					result.ProviderFailure = event.Response.Error.Code
				}
			}
			if usage := event.Response.Usage; usage != nil {
				result.InputTokens = usage.InputTokens
				result.OutputTokens = usage.OutputTokens
				if usage.InputDetails != nil {
					result.CachedTokens = usage.InputDetails.CachedTokens
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return result, fmt.Errorf("responses: stream ended abnormally: %w", err)
	}

	// Emit every registered call, not only the ones that received a closing event. A
	// call announced by output_item.added is real even if the stream was cut short
	// before output_item.done, and dropping it would silently turn a tool-using turn
	// into a plain answer.
	//
	// The order is deterministic so a turn with two tool calls behaves the same way
	// twice.
	ids := make([]string, 0, len(callByItem))
	for id := range callByItem {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		call := callByItem[id]
		if builder := argumentsByItem[id]; builder != nil && strings.TrimSpace(call.Arguments) == "" {
			call.Arguments = builder.String()
		}
		result.ToolCalls = append(result.ToolCalls, *call)
	}

	return result, nil
}

// needsResponsesTransport reports whether a request must use the Responses API.
//
// The rule comes from the capability matrix, not from a name comparison, so a model
// added to the registry with the same constraint is routed correctly without touching
// this file.
func needsResponsesTransport(modelID string, useTools bool) bool {
	if !useTools {
		// Without tools, Chat Completions serves these models correctly, and staying on
		// the older path keeps the blast radius of this transport small.
		return false
	}
	constraint, known := provider.ToolCallingConstraintFor(modelID)
	return known && constraint.NeedsResponsesAPI
}

// responsesPayloadIsValid is used by tests to assert the produced body parses and
// carries the fields the endpoint requires.
func responsesPayloadIsValid(body []byte) error {
	var decoded responsesRequest
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	if strings.TrimSpace(decoded.Model) == "" {
		return errors.New("responses: payload has no model")
	}
	if len(decoded.Input) == 0 {
		return errors.New("responses: payload has no input")
	}
	if decoded.MaxOutputTokens <= 0 {
		return errors.New("responses: payload has no output limit")
	}
	return nil
}

func firstNonBlank(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
