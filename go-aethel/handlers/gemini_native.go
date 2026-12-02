// STATUS: DIAMANT VGT SUPREME
package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// ═══════════════════════════════════════════════════════════════════════════
// GEMINI NATIVE TRANSPORT
// ═══════════════════════════════════════════════════════════════════════════
//
// Gemini has been reached through Google's OpenAI-compatibility endpoint
// (/v1beta/openai/chat/completions). That endpoint works, and it is why the existing
// code could send a flat reasoning_effort. It also cannot express two things the
// native API requires:
//
//   - Thought Signatures. The compatibility layer has no field for them, and Google
//     requires them to be returned with the next request when function calling is in
//     play. Without them the model loses the reasoning behind its own tool call.
//   - The native thinking configuration, which is generationConfig.thinkingConfig
//     .thinkingLevel with exactly low | medium | high. "minimal" is rejected.
//
// This transport is therefore used only where the compatibility endpoint cannot serve
// the request. Everything else stays on the path that is already proven.

const geminiNativeBase = "https://generativelanguage.googleapis.com/v1beta/models/"

// geminiNativeEndpoint builds the native streaming endpoint. alt=sse makes the API
// emit server-sent events rather than a JSON array, which lets the translation layer
// read it with the same scanner the other transports use.
func geminiNativeEndpoint(modelID string, stream bool) string {
	model := strings.TrimPrefix(strings.TrimSpace(modelID), "gemini/")
	method := "generateContent"
	if stream {
		method = "streamGenerateContent"
	}
	return geminiNativeBase + model + ":" + method + "?alt=sse"
}

// needsGeminiNativeTransport reports whether a request requires the native API.
//
// The rule is the same one the capability matrix already encodes for OpenAI: a
// combination that the compatibility layer cannot express must not be sent to it. For
// Gemini that is function calling, because the signatures that make it correct have no
// representation on the compatibility shape.
func needsGeminiNativeTransport(modelID string, useTools bool) bool {
	if !useToolTransport(modelID) {
		return false
	}
	return useTools
}

// useToolTransport reports whether this model is reached through the native path at
// all. Kept separate so the decision has one home.
func useToolTransport(modelID string) bool {
	return strings.HasPrefix(strings.TrimSpace(modelID), "gemini/")
}

// ─── wire types ────────────────────────────────────────────────────────────

type geminiRequest struct {
	Contents          []geminiContent         `json:"contents"`
	SystemInstruction *geminiContent          `json:"systemInstruction,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
	Tools             []geminiTool            `json:"tools,omitempty"`
	// CachedContent references an explicit cache object by name. Empty means the
	// implicit cache, which needs no reference.
	CachedContent string `json:"cachedContent,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text,omitempty"`
	// Thought marks a part as reasoning rather than answer text.
	Thought bool `json:"thought,omitempty"`
	// ThoughtSignature must be returned unchanged with the following request when
	// function calling is used. Dropping it is not a degradation the API reports; it
	// is a silent loss of the model's own reasoning context.
	ThoughtSignature string              `json:"thoughtSignature,omitempty"`
	FunctionCall     *geminiFunctionCall `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResp `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string                 `json:"name"`
	Args map[string]interface{} `json:"args,omitempty"`
}

type geminiFunctionResp struct {
	Name     string                 `json:"name"`
	Response map[string]interface{} `json:"response,omitempty"`
}

type geminiGenerationConfig struct {
	Temperature     *float64              `json:"temperature,omitempty"`
	MaxOutputTokens int                   `json:"maxOutputTokens,omitempty"`
	ThinkingConfig  *geminiThinkingConfig `json:"thinkingConfig,omitempty"`
}

type geminiThinkingConfig struct {
	// ThinkingLevel is exactly low | medium | high. "minimal" is refused, which is why
	// the level always comes from the capability matrix rather than from the caller.
	ThinkingLevel string `json:"thinkingLevel,omitempty"`
	// IncludeThoughts asks for the reasoning to be returned so it can be shown.
	IncludeThoughts bool `json:"includeThoughts,omitempty"`
}

type geminiTool struct {
	FunctionDeclarations []geminiFunctionDeclaration `json:"functionDeclarations"`
}

type geminiFunctionDeclaration struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
}

type geminiChunk struct {
	Candidates []struct {
		Content      geminiContent `json:"content"`
		FinishReason string        `json:"finishReason,omitempty"`
	} `json:"candidates"`
	UsageMetadata *geminiUsageMetadata `json:"usageMetadata,omitempty"`
}

type geminiUsageMetadata struct {
	PromptTokenCount        int `json:"promptTokenCount"`
	CandidatesTokenCount    int `json:"candidatesTokenCount"`
	CachedContentTokenCount int `json:"cachedContentTokenCount"`
}

// geminiToolCall is the assembled tool invocation handed back to the caller.
type geminiToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ─── thought signature store ───────────────────────────────────────────────

// geminiSignatureStore keeps thought signatures across a stateless round trip.
//
// The native API requires a signature to be returned with the part that produced it.
// Aethel's client sends the conversation back as text, so the signature has no place
// to live on the wire. The store keeps it keyed by the text of the part that carried
// it, which is the one identity that survives that round trip unchanged.
//
// It is bounded because it is fed by remote responses: an unbounded signature cache is
// a memory leak a server can drive.
type geminiSignatureStore struct {
	mu      sync.Mutex
	entries map[string]string
	order   []string
	max     int
}

const geminiSignatureStoreLimit = 512

func newGeminiSignatureStore(max int) *geminiSignatureStore {
	if max <= 0 {
		max = geminiSignatureStoreLimit
	}
	return &geminiSignatureStore{entries: make(map[string]string), max: max}
}

// defaultGeminiSignatures is the process-wide store the transports share.
var defaultGeminiSignatures = newGeminiSignatureStore(geminiSignatureStoreLimit)

func geminiSignatureKey(text string) string {
	normalised := strings.TrimSpace(text)
	if normalised == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(normalised))
	return hex.EncodeToString(sum[:])
}

// Store records a signature for the part text that produced it.
func (s *geminiSignatureStore) Store(text, signature string) {
	if s == nil || strings.TrimSpace(signature) == "" {
		return
	}
	key := geminiSignatureKey(text)
	if key == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.entries[key]; !exists {
		// Oldest first eviction. A signature is only useful for the turn that is about
		// to be sent, so the oldest entry is the least likely to be needed.
		if len(s.order) >= s.max {
			oldest := s.order[0]
			s.order = s.order[1:]
			delete(s.entries, oldest)
		}
		s.order = append(s.order, key)
	}
	s.entries[key] = signature
}

// Lookup returns the signature recorded for a part text, if any.
func (s *geminiSignatureStore) Lookup(text string) string {
	if s == nil {
		return ""
	}
	key := geminiSignatureKey(text)
	if key == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[key]
}

// Len reports the number of stored signatures.
func (s *geminiSignatureStore) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// ─── payload ───────────────────────────────────────────────────────────────

// buildGeminiPayload converts an assembled chat request into the native shape.
//
// The system prompt becomes systemInstruction rather than a message: a system message
// in contents is rejected by the native API.
func buildGeminiPayload(
	modelID string,
	systemPrompt string,
	messages []map[string]interface{},
	tools []map[string]interface{},
	request ChatRequest,
	signatures *geminiSignatureStore,
) ([]byte, error) {
	if strings.TrimSpace(modelID) == "" {
		return nil, errors.New("gemini: model is required")
	}
	if signatures == nil {
		signatures = defaultGeminiSignatures
	}

	payload := geminiRequest{Contents: make([]geminiContent, 0, len(messages))}
	if strings.TrimSpace(systemPrompt) != "" {
		payload.SystemInstruction = &geminiContent{
			Parts: []geminiPart{{Text: systemPrompt}},
		}
	}

	for _, message := range messages {
		converted, err := convertToGeminiContent(message, signatures)
		if err != nil {
			return nil, err
		}
		if converted == nil {
			continue
		}
		payload.Contents = append(payload.Contents, *converted)
	}
	if len(payload.Contents) == 0 {
		return nil, errors.New("gemini: at least one content entry is required")
	}

	payload.Tools = convertToGeminiTools(tools)

	config := &geminiGenerationConfig{}
	if request.MaxTokens > 0 {
		config.MaxOutputTokens = request.MaxTokens
	}
	// The thinking level comes from the matrix. Sending "minimal" is rejected by the
	// vendor rather than clamped, so an unvalidated pass-through would fail the request.
	if level := ensureReasoningLevelIsLegal(modelID, request.ReasoningEffort); level != "" && level != "none" {
		config.ThinkingConfig = &geminiThinkingConfig{
			ThinkingLevel:   level,
			IncludeThoughts: strings.EqualFold(strings.TrimSpace(request.ReasoningVisibility), "visible"),
		}
	}
	// A temperature alongside a thinking level is not meaningful; it is only sent when
	// no thinking configuration is present.
	if config.ThinkingConfig == nil && request.Temperature > 0 {
		temperature := request.Temperature
		config.Temperature = &temperature
	}
	if config.MaxOutputTokens > 0 || config.ThinkingConfig != nil || config.Temperature != nil {
		payload.GenerationConfig = config
	}

	return json.Marshal(payload)
}

// convertToGeminiContent maps one internal message onto a content entry.
func convertToGeminiContent(message map[string]interface{}, signatures *geminiSignatureStore) (*geminiContent, error) {
	role, _ := message["role"].(string)
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		return nil, nil
	}
	// A system message is carried by systemInstruction. Emitting it here as well would
	// duplicate the contract.
	if role == "system" || role == "developer" {
		return nil, nil
	}
	// The native API names the assistant role "model".
	geminiRole := role
	if role == "assistant" {
		geminiRole = "model"
	} else if role != "user" {
		// Tool results arrive as role "tool"; they become functionResponse parts on a
		// user turn, which is how the native API models them.
		if role != "tool" {
			return nil, nil
		}
		geminiRole = "user"
	}

	converted := &geminiContent{Role: geminiRole, Parts: make([]geminiPart, 0, 1)}

	// A tool result message carries the function response rather than text.
	if role == "tool" {
		name, _ := message["name"].(string)
		if strings.TrimSpace(name) == "" {
			name, _ = message["tool_call_id"].(string)
		}
		content, _ := message["content"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, nil
		}
		converted.Parts = append(converted.Parts, geminiPart{
			FunctionResponse: &geminiFunctionResp{
				Name:     name,
				Response: map[string]interface{}{"result": content},
			},
		})
		return converted, nil
	}

	switch content := message["content"].(type) {
	case string:
		if strings.TrimSpace(content) == "" {
			return nil, nil
		}
		part := geminiPart{Text: content}
		// The signature that belongs to a model turn is restored here. Returning a model
		// part without its signature is accepted by the API and silently loses the
		// reasoning that produced it.
		if geminiRole == "model" {
			if signature := signatures.Lookup(content); signature != "" {
				part.ThoughtSignature = signature
			}
		}
		converted.Parts = append(converted.Parts, part)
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
					converted.Parts = append(converted.Parts, geminiPart{Text: text})
				}
			case "image_url", "input_image":
				// The native API takes inline data, not a URL. A remote URL would have to
				// be fetched by Google, which this transport does not rely on, so the
				// part is skipped rather than sent in a shape the API rejects.
				continue
			}
		}
	case nil:
		// A model turn whose only content is a tool call has no text; the call itself is
		// carried separately by the caller.
		return nil, nil
	default:
		return nil, nil
	}

	if len(converted.Parts) == 0 {
		return nil, nil
	}
	return converted, nil
}

// convertToGeminiTools flattens the tool definitions into function declarations.
func convertToGeminiTools(tools []map[string]interface{}) []geminiTool {
	if len(tools) == 0 {
		return nil
	}
	declarations := make([]geminiFunctionDeclaration, 0, len(tools))
	for _, tool := range tools {
		inner, ok := tool["function"].(map[string]interface{})
		if !ok {
			inner = tool
		}
		name, _ := inner["name"].(string)
		if strings.TrimSpace(name) == "" {
			continue
		}
		description, _ := inner["description"].(string)
		parameters, _ := inner["parameters"].(map[string]interface{})
		declarations = append(declarations, geminiFunctionDeclaration{
			Name:        name,
			Description: description,
			Parameters:  parameters,
		})
	}
	if len(declarations) == 0 {
		return nil
	}
	return []geminiTool{{FunctionDeclarations: declarations}}
}

// ─── stream decoding ───────────────────────────────────────────────────────

// decodeGeminiStream reads a native stream.
//
// Two shapes are accepted because both are real: with alt=sse the API emits
// server-sent events, and without it the API emits a JSON array. Supporting only one
// would make the transport depend on a query parameter staying honoured.
func decodeGeminiStream(body io.Reader) ([]geminiChunk, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("gemini: stream could not be read: %w", err)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, nil
	}

	// Server-sent events.
	if strings.Contains(trimmed, "data:") {
		chunks := make([]geminiChunk, 0, 8)
		for _, line := range strings.Split(trimmed, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" || payload == "[DONE]" {
				continue
			}
			var chunk geminiChunk
			if json.Unmarshal([]byte(payload), &chunk) == nil {
				chunks = append(chunks, chunk)
			}
		}
		return chunks, nil
	}

	// A JSON array.
	if strings.HasPrefix(trimmed, "[") {
		var chunks []geminiChunk
		if err := json.Unmarshal([]byte(trimmed), &chunks); err == nil {
			return chunks, nil
		}
	}

	// A single object, or newline-delimited objects.
	chunks := make([]geminiChunk, 0, 1)
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	for {
		var chunk geminiChunk
		if err := decoder.Decode(&chunk); err != nil {
			break
		}
		chunks = append(chunks, chunk)
	}
	if len(chunks) == 0 {
		return nil, errors.New("gemini: stream could not be decoded")
	}
	return chunks, nil
}
