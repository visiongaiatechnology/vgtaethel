// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"encoding/json"
	"errors"
	"strings"

	"go-aethel/provider"
)

// ═══════════════════════════════════════════════════════════════════════════
// OPENAI RESPONSES TRANSPORT
// ═══════════════════════════════════════════════════════════════════════════
//
// Astra and Sol cannot carry tools on Chat Completions at all: tool calling with
// reasoning requires the Responses API, and neither model can switch thinking off to
// work around it. Until this file existed, that combination was refused outright.
//
// The two transports differ in almost every field name, which is why this is a
// separate builder rather than a flag on the existing one:
//
//	             Chat Completions                 Responses
//	endpoint     /v1/chat/completions             /v1/responses
//	system       messages[0].role=system          instructions
//	input        messages[]                       input[] with typed content parts
//	tools        {type:function, function:{...}}  {type:function, name, parameters}
//	limit        max_tokens                       max_output_tokens
//	reasoning    reasoning_effort                 reasoning.effort
//	caching      (implicit)                       prompt_cache_options
//	stream       choices[].delta.content          response.output_text.delta
//
// Everything in this file is a pure function over bytes so the exact wire format can
// be asserted in a test. The parts that touch the network live in chat_handlers.go.

// responsesEndpoint is the OpenAI Responses API. It is a separate path on the same
// host, not a parameter, which is why it is a constant.
const responsesEndpoint = "https://api.openai.com/v1/responses"

// Responses API ceilings. max_output_tokens replaces max_tokens and is required for
// these models: omitting it lets the model choose, which makes cost unbounded.
const (
	responsesDefaultMaxOutputTokens = 16000
	responsesCacheTTL               = "30m"
	// responsesOutputTextEvent is the only event carrying answer text.
	responsesOutputTextEvent = "response.output_text.delta"
	// responsesCompletedEvent carries usage and the final output array.
	responsesCompletedEvent = "response.completed"
	// responsesReasoningDeltaEvent carries visible reasoning summary text when the
	// caller asked for it.
	responsesReasoningDeltaEvent = "response.reasoning_summary_text.delta"
	// responsesFunctionCallArgsEvent carries streamed tool arguments.
	responsesFunctionCallArgsDeltaEvent = "response.function_call_arguments.delta"
	// responsesOutputItemDoneEvent closes a function_call item.
	responsesOutputItemDoneEvent = "response.output_item.done"
	// responsesOutputItemAddedEvent announces a function_call before its arguments
	// stream in. It is handled because a stream that ends without the closing done
	// event — a timeout, a dropped connection — would otherwise lose the call
	// entirely, and a lost tool call looks like a model that simply declined to act.
	responsesOutputItemAddedEvent = "response.output_item.added"
)

// responsesRequest is the payload for POST /v1/responses.
//
// Field names are the wire contract. `omitempty` is used only where the API treats an
// absent field as "use the default"; a field that must be stated explicitly is always
// serialised.
type responsesRequest struct {
	Model string `json:"model"`
	// Instructions replaces a system message. It is a top-level string, not a message.
	Instructions string `json:"instructions,omitempty"`
	// Input is an array of message objects whose content is typed.
	Input []responsesInputMessage `json:"input"`
	// Tools are flat: name and parameters sit at the top level, not nested under
	// "function" as on Chat Completions.
	Tools []responsesTool `json:"tools,omitempty"`
	// Reasoning carries the effort. mode is a separate, independent axis and is only
	// set when the caller asked for it.
	Reasoning *responsesReasoning `json:"reasoning,omitempty"`
	// MaxOutputTokens is required for the models that use this endpoint.
	MaxOutputTokens int `json:"max_output_tokens"`
	// Stream selects server-sent events.
	Stream bool `json:"stream"`
	// PromptCacheOptions is where the cache behaviour of this endpoint is expressed.
	// Gpt-6 models accept "implicit" (the model places the breakpoint) and "explicit"
	// (the request places it with prompt_cache_breakpoint). Implicit is the default
	// here because it needs no per-content annotation and cannot be got wrong.
	PromptCacheOptions *responsesCacheOptions `json:"prompt_cache_options,omitempty"`
	// Temperature is omitted for reasoning models: the vendor rejects a temperature
	// alongside reasoning effort on this endpoint.
	Temperature *float64 `json:"temperature,omitempty"`
}

type responsesInputMessage struct {
	Role    string                 `json:"role"`
	Content []responsesContentPart `json:"content"`
}

type responsesContentPart struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// ImageURL carries a vision input. Chat Completions uses image_url.url; this
	// endpoint uses input_image.image_url as a flat string.
	ImageURL string `json:"image_url,omitempty"`
}

type responsesTool struct {
	Type        string                 `json:"type"`
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
	// Strict asks the model to conform exactly to the schema. Left off unless the
	// schema is known to satisfy the vendor's strict-mode subset, because a schema it
	// rejects fails the whole request.
	Strict bool `json:"strict,omitempty"`
}

type responsesReasoning struct {
	Effort string `json:"effort,omitempty"`
	// Mode is the independent axis. "pro" is not a depth and must never be folded into
	// effort; it is set only when the caller asked for it explicitly.
	Mode string `json:"mode,omitempty"`
}

type responsesCacheOptions struct {
	Mode string `json:"mode,omitempty"`
	TTL  string `json:"ttl,omitempty"`
}

// buildResponsesPayload converts an already-assembled chat request into the Responses
// wire format.
//
// It takes the system prompt and messages the caller has already prepared rather than
// re-deriving them, so the two transports cannot disagree about what the model was
// told. The cache ordering established in buildChatSystemPrompt therefore applies to
// both.
func buildResponsesPayload(
	modelID string,
	systemPrompt string,
	messages []map[string]interface{},
	tools []map[string]interface{},
	request ChatRequest,
	stream bool,
) ([]byte, error) {
	if strings.TrimSpace(modelID) == "" {
		return nil, errors.New("responses: model is required")
	}

	payload := responsesRequest{
		Model:        modelID,
		Instructions: systemPrompt,
		Input:        make([]responsesInputMessage, 0, len(messages)),
		Stream:       stream,
	}

	for _, message := range messages {
		converted, err := convertToResponsesMessage(message)
		if err != nil {
			return nil, err
		}
		if converted == nil {
			continue
		}
		payload.Input = append(payload.Input, *converted)
	}
	if len(payload.Input) == 0 {
		return nil, errors.New("responses: at least one input message is required")
	}

	payload.Tools = convertToResponsesTools(tools)

	// Reasoning effort is resolved through the capability matrix, so this transport
	// cannot invent a level the model rejects. Astra and Sol have no provider default,
	// which is why an empty result is tolerated here rather than filled in.
	if level, _, known := provider.NormalizeReasoningLevel(modelID, provider.ReasoningLevel(request.ReasoningEffort)); known && level != "" {
		payload.Reasoning = &responsesReasoning{Effort: string(level)}
		if capability, ok := provider.ReasoningCapabilityFor(modelID); ok && capability.SupportsProMode {
			if mode := strings.ToLower(strings.TrimSpace(request.ReasoningMode)); mode == "pro" {
				payload.Reasoning.Mode = "pro"
			}
		}
	}

	payload.MaxOutputTokens = request.MaxTokens
	if payload.MaxOutputTokens <= 0 {
		payload.MaxOutputTokens = responsesDefaultMaxOutputTokens
	}

	// Caching is expressed here rather than left implicit. These models cache by
	// themselves, but stating the mode and TTL makes the behaviour reviewable instead
	// of inferred.
	payload.PromptCacheOptions = &responsesCacheOptions{Mode: "implicit", TTL: responsesCacheTTL}

	// A temperature alongside ACTIVE reasoning is rejected by the vendor. The test is
	// the resolved effort, not the presence of the object: an explicit "none" still
	// builds a reasoning object, and treating that as active would strip a temperature
	// from a request that has no reasoning running at all.
	reasoningActive := payload.Reasoning != nil && payload.Reasoning.Effort != "" && payload.Reasoning.Effort != string(provider.ReasoningNone)
	if !reasoningActive && request.Temperature > 0 {
		temperature := request.Temperature
		payload.Temperature = &temperature
	}

	return json.Marshal(payload)
}

// convertToResponsesMessage maps one internal message onto the Responses shape.
//
// Multimodal content is converted rather than dropped: a vision request that silently
// lost its image would answer about nothing.
func convertToResponsesMessage(message map[string]interface{}) (*responsesInputMessage, error) {
	role, _ := message["role"].(string)
	role = strings.TrimSpace(role)
	if role == "" {
		return nil, nil
	}
	// A system message becomes instructions, which is a top-level field. Sending it as
	// an input message with role "system" is accepted as a developer message by some
	// models and rejected by others, so it is skipped here and carried by Instructions.
	if role == "system" {
		return nil, nil
	}
	if role == "developer" {
		// Already in the target vocabulary.
	} else if role != "user" && role != "assistant" {
		return nil, nil
	}

	converted := &responsesInputMessage{Role: role, Content: make([]responsesContentPart, 0, 1)}
	switch content := message["content"].(type) {
	case string:
		if strings.TrimSpace(content) == "" {
			return nil, nil
		}
		converted.Content = append(converted.Content, responsesContentPart{Type: responsesTextTypeForRole(role), Text: content})
	case []interface{}:
		for _, rawPart := range content {
			part, ok := rawPart.(map[string]interface{})
			if !ok {
				continue
			}
			partType, _ := part["type"].(string)
			switch partType {
			case "text", "input_text", "output_text":
				if text, _ := part["text"].(string); strings.TrimSpace(text) != "" {
					converted.Content = append(converted.Content, responsesContentPart{Type: responsesTextTypeForRole(role), Text: text})
				}
			case "image_url", "input_image":
				url := extractImageURL(part)
				if url == "" {
					continue
				}
				converted.Content = append(converted.Content, responsesContentPart{Type: "input_image", ImageURL: url})
			}
		}
	default:
		return nil, nil
	}

	if len(converted.Content) == 0 {
		return nil, nil
	}
	return converted, nil
}

// responsesTextTypeForRole picks the content type the endpoint expects. Assistant
// turns are output_text; user and developer turns are input_text. Sending the wrong
// one is rejected.
func responsesTextTypeForRole(role string) string {
	if role == "assistant" {
		return "output_text"
	}
	return "input_text"
}

// extractImageURL accepts both the Chat Completions nesting and the flat form, so a
// message prepared for the other transport still converts.
func extractImageURL(part map[string]interface{}) string {
	if nested, ok := part["image_url"].(map[string]interface{}); ok {
		if url, _ := nested["url"].(string); strings.TrimSpace(url) != "" {
			return url
		}
	}
	if url, ok := part["image_url"].(string); ok {
		return strings.TrimSpace(url)
	}
	return ""
}

// convertToResponsesTools flattens the Chat Completions tool schema.
//
// On Chat Completions a tool is {"type":"function","function":{"name":…}}. On the
// Responses endpoint it is {"type":"function","name":…}. Passing the nested form is
// rejected, so the transformation is explicit rather than hoped for.
func convertToResponsesTools(tools []map[string]interface{}) []responsesTool {
	if len(tools) == 0 {
		return nil
	}
	converted := make([]responsesTool, 0, len(tools))
	for _, tool := range tools {
		inner, ok := tool["function"].(map[string]interface{})
		if !ok {
			continue
		}
		name, _ := inner["name"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		description, _ := inner["description"].(string)
		parameters, _ := inner["parameters"].(map[string]interface{})
		if parameters == nil {
			// A tool without a schema is not callable; the endpoint rejects it.
			parameters = map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
		}
		converted = append(converted, responsesTool{
			Type:        "function",
			Name:        name,
			Description: description,
			Parameters:  parameters,
		})
	}
	if len(converted) == 0 {
		return nil
	}
	return converted
}

// ═══════════════════════════════════════════════════════════════════════════
// STREAM EVENTS
// ═══════════════════════════════════════════════════════════════════════════

// responsesEvent is one server-sent event of the Responses stream.
type responsesEvent struct {
	Type   string `json:"type"`
	Delta  string `json:"delta"`
	ItemID string `json:"item_id"`
	CallID string `json:"call_id"`
	Name   string `json:"name"`
	Item   *struct {
		Type      string `json:"type"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		CallID    string `json:"call_id"`
		ID        string `json:"id"`
	} `json:"item"`
	Response *struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Usage  *struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
			InputDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"response"`
}

// responsesStreamResult is what a completed stream yields.
type responsesStreamResult struct {
	Text            string
	ReasoningText   string
	ToolCalls       []responsesToolCall
	InputTokens     int
	OutputTokens    int
	CachedTokens    int
	ResponseID      string
	StopReason      string
	ProviderFailure string
}

// responsesToolCall is a tool invocation the model requested.
type responsesToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
