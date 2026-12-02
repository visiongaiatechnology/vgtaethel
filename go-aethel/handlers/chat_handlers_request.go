package handlers

import (
	"encoding/json"
	"fmt"
	"go-aethel/provider"
	"net/http"
	"strings"
)

type chatSetup struct {
	req              ChatRequest
	flusher          http.Flusher
	flusherOK        bool
	apiKey           string
	dsKey            string
	geminiKey        string
	claudeKey        string
	openaiNativeKey  string
	localOpenAIURL   string
	localOpenAIKey   string
	isOllama         bool
	isLocalOpenAI    bool
	isDeepSeek       bool
	isGemini         bool
	isClaude         bool
	isOpenAINative   bool
	useClaudeAdapter bool
	actualModelID    string
}

func prepareChatRequest(w http.ResponseWriter, r *http.Request) (chatSetup, bool) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return chatSetup{}, false
	}

	apiKey := state.getAPIKey()
	dsKey := state.getDeepSeekKey()

	var req ChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Invalid JSON body.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if state.providers == nil {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Provider registry unavailable.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if selected, changed := state.providers.SelectAvailable(req.ModelID, state, req.UseTools, req.LiveOperatorActive); changed {
		req.ModelID = selected.ID
		fmt.Fprint(w, "data: [SYSTEM WARNING]: Der angeforderte Provider ist nicht verfügbar; Aethel wurde sicher zu einem konfigurierten Core geroutet.\n\n")
		if ok {
			flusher.Flush()
		}
	}
	_, toolsAllowed, registryErr := state.providers.ValidateChat(req.ModelID, req.SystemPrompt, req.Messages, req.UseTools, req.LiveOperatorActive)
	if registryErr != nil {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: %s.\n\n", registryErr.Error())
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if req.UseTools && !toolsAllowed {
		fmt.Fprintf(w, "data: [SYSTEM WARNING]: Selected model has no verified tool capability; continuing in chat-only mode.\n\n")
		if ok {
			flusher.Flush()
		}
		req.UseTools = false
	}

	currentSessionChangesMu.Lock()
	currentSessionChanges = []FileChange{}
	currentSessionChangesMu.Unlock()

	isOllama := strings.HasPrefix(req.ModelID, "ollama/")
	isLocalOpenAI := strings.HasPrefix(req.ModelID, "local-openai/")
	isDeepSeek := strings.HasPrefix(req.ModelID, "deepseek/")
	isGemini := strings.HasPrefix(req.ModelID, "gemini/")
	isClaude := strings.HasPrefix(req.ModelID, "claude/")
	isOpenAINative := strings.HasPrefix(req.ModelID, "openai-native/")
	useClaudeAdapter := isClaude

	geminiKey := state.getGeminiKey()
	claudeKey := state.getClaudeKey()
	openaiNativeKey := state.getOpenAIKey()
	localOpenAIURL, localOpenAIKey := provider.ConfiguredLocalOpenAI()

	if isDeepSeek && dsKey == "" {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: DeepSeek API Key nicht konfiguriert. Bitte in den Settings eingeben.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if isGemini && geminiKey == "" {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Google Gemini API Key nicht konfiguriert. Bitte in den Settings eingeben.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if isClaude && claudeKey == "" {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Anthropic Claude API Key nicht konfiguriert. Bitte in den Settings eingeben.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if isOpenAINative && openaiNativeKey == "" {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: OpenAI API Key nicht konfiguriert. Bitte in den Settings eingeben.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if isLocalOpenAI && localOpenAIURL == "" {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Lokaler OpenAI-kompatibler Endpunkt nicht konfiguriert. Bitte in den Settings eingeben.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}
	if !isDeepSeek && !isOllama && !isLocalOpenAI && !isGemini && !isClaude && !isOpenAINative && apiKey == "" {
		fmt.Fprintf(w, "data: [SYSTEM ERROR]: Groq API Key nicht konfiguriert.\n\n")
		if ok {
			flusher.Flush()
		}
		return chatSetup{}, false
	}

	actualModelID := req.ModelID
	if isDeepSeek {
		actualModelID = strings.TrimPrefix(req.ModelID, "deepseek/")
	} else if isOllama {
		actualModelID = strings.TrimPrefix(req.ModelID, "ollama/")
		if actualModelID == "local-fallback" {
			fmt.Fprintf(w, "data: [SYSTEM ERROR]: Kein lokales Ollama gefunden. Bitte vergewissere dich, dass Ollama gestartet ist und Modelle installiert sind.\n\n")
			if ok {
				flusher.Flush()
			}
			return chatSetup{}, false
		}
	} else if isLocalOpenAI {
		actualModelID = strings.TrimPrefix(req.ModelID, "local-openai/")
	} else if isGemini {
		actualModelID = strings.TrimPrefix(req.ModelID, "gemini/")
	} else if isClaude {
		actualModelID = strings.TrimPrefix(req.ModelID, "claude/")
		switch actualModelID {
		// The API is addressed with the bare vendor model name. The dated Haiku
		// identifier is kept whole because that is the name Anthropic publishes.
		case "claude-sonnet-5-5":
			actualModelID = "claude-sonnet-5-5"
		case "claude-opus-5-5":
			actualModelID = "claude-opus-5-5"
		case "claude-fable-5-1":
			actualModelID = "claude-fable-5-1"
		case "claude-haiku-4-5-20251001":
			actualModelID = "claude-haiku-4-5-20251001"
		}
	} else if isOpenAINative {
		actualModelID = strings.TrimPrefix(req.ModelID, "openai-native/")
	} else {
		switch actualModelID {
		case "meta-llama/llama-4-scout-17b-16e-instruct":
			// llama-4-scout-17b-16e-instruct is deprecated and being turned off soon;
			// route it to openai/gpt-oss-120b as recommended by Groq.
			actualModelID = "openai/gpt-oss-120b"
		}
	}
	return chatSetup{
		req:              req,
		flusher:          flusher,
		flusherOK:        ok,
		apiKey:           apiKey,
		dsKey:            dsKey,
		geminiKey:        geminiKey,
		claudeKey:        claudeKey,
		openaiNativeKey:  openaiNativeKey,
		localOpenAIURL:   localOpenAIURL,
		localOpenAIKey:   localOpenAIKey,
		isOllama:         isOllama,
		isLocalOpenAI:    isLocalOpenAI,
		isDeepSeek:       isDeepSeek,
		isGemini:         isGemini,
		isClaude:         isClaude,
		isOpenAINative:   isOpenAINative,
		useClaudeAdapter: useClaudeAdapter,
		actualModelID:    actualModelID,
	}, true
}
