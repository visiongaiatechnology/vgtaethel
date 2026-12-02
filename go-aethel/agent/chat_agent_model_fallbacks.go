package agent

import (
	"encoding/json"
	"fmt"
	"go-aethel/skills"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	fallbackCartographyPath   = regexp.MustCompile(`"path"\s*:\s*"([^"]+)"`)
	fallbackCartographyOutput = regexp.MustCompile(`"output_path"\s*:\s*"([^"]+)"`)
	fallbackCartographyMax    = regexp.MustCompile(`"max_files"\s*:\s*([0-9]+)`)
)

// Some otherwise tool-capable providers occasionally serialize a dedicated
// cartography call as a bare JSON object in assistant text. This narrow bridge
// accepts only that exact, explicitly requested operation; it never promotes
// arbitrary model text into a tool call.
func promoteCodeCartographyFallback(result *agentInferenceResult, objective string) {
	if result == nil || len(result.ToolCalls) != 0 || !strings.Contains(strings.ToLower(objective), "kartografie") {
		return
	}
	raw := strings.TrimSpace(result.Text)
	for _, candidate := range bareJSONObjectCandidates(raw) {
		pathMatch := fallbackCartographyPath.FindStringSubmatch(candidate)
		outputMatch := fallbackCartographyOutput.FindStringSubmatch(candidate)
		if len(pathMatch) != 2 || len(outputMatch) != 2 || strings.TrimSpace(pathMatch[1]) == "" {
			continue
		}
		output := strings.ReplaceAll(outputMatch[1], `\\`, `\`)
		if filepath.Ext(output) != ".md" {
			continue
		}
		args := skills.CodeCartographyArgs{Path: strings.ReplaceAll(pathMatch[1], `\\`, `\`), OutputPath: output}
		if maxMatch := fallbackCartographyMax.FindStringSubmatch(candidate); len(maxMatch) == 2 {
			var maxFiles int
			if _, err := fmt.Sscanf(maxMatch[1], "%d", &maxFiles); err == nil && maxFiles >= 1 && maxFiles <= skills.CartographyMaxFiles {
				args.MaxFiles = maxFiles
			}
		}
		encoded, err := json.Marshal(args)
		if err != nil {
			return
		}
		result.Err = nil
		result.ToolCalls = []AgentToolCall{{ID: "fallback_cartography_1", Name: "code_cartography", Arguments: encoded}}
		result.Text = ""
		return
	}

}

// bareJSONObjectCandidates extracts independent JSON-shaped objects without
// requiring their string values to be valid JSON escapes. This is necessary
// for Windows paths that a provider printed with single backslashes.
func bareJSONObjectCandidates(raw string) []string {
	objects := make([]string, 0, 3)
	depth, start := 0, -1
	inString, escaped := false, false
	for index := 0; index < len(raw); index++ {
		char := raw[index]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if char == '\\' {
				escaped = true
				continue
			}
			if char == '"' {
				inString = false
			}
			continue
		}
		switch char {
		case '"':
			inString = true
		case '{':
			if depth == 0 {
				start = index
			}
			depth++
		case '}':
			if depth == 0 {
				continue
			}
			depth--
			if depth == 0 && start >= 0 {
				objects = append(objects, raw[start:index+1])
				start = -1
			}
		}
	}
	return objects
}

// shouldEnableAgentTools is deliberately conservative. A persistent run is
// also used for ordinary conversation, where exposing control tools invites a
// model to act instead of simply answering. Tool schemas are supplied only for
// an explicit operational request; all actual execution remains policy-gated.
func shouldEnableAgentTools(objective string) bool {
	text := normalizeAgentObjective(objective)
	if text == "" {
		return false
	}
	operationalTerms := []string{
		"datei", "ordner", "verzeichnis", "workspace", "pfad", "öffne", "schau", "prüf", "analys", "liste", "suche", "recherch",
		"erstelle", "schreib", "ändere", "bearbeit", "sortier", "verschieb", "lösche", "starte", "führe", "klick", "tippe",
		"browser", "youtube", "musik", "video", "screenshot", "bildschirm", "computer", "terminal", "code", "kartografie", "architektur", "programm", "build", "test", "install",
		"global watch", "osint", "lagebild", "lage", "intelligence", "beobachtung", "warnung", "alert", "briefing", "feed", "quelle", "nexus-kontext", "nexus context", "weltkarte", "globus", "globe", "ereignis",
		"aktuelle weltlage", "aktuell weltweit", "weltgeschehen", "nachrichtenlage", "nachrichten", "news", "bedrohung", "geopolit",
		"wetter", "weather", "temperatur", "forecast", "vorhersage", "bitcoin", "btc", "ethereum", "goldpreis", "gold price", "kurs",
		"postfach", "inbox", "e-mail", "email", "neue mails", "ungelesene mails", "mail senden",
		"tab", "ansicht", "bereich", "live-globus", "live globus", "sphere", "sphaere", "personal core", "run center", "agent tracker", "agentenplan", "agent plan",
		"oeffne", "pruef", "aendere", "loesche", "fuehre",
	}
	for _, term := range operationalTerms {
		if strings.Contains(text, term) {
			return true
		}
	}
	return false
}

func normalizeAgentObjective(objective string) string {
	replacer := strings.NewReplacer(
		"\u00e4", "ae", "\u00f6", "oe", "\u00fc", "ue", "\u00df", "ss",
		"\u00c3\u00a4", "ae", "\u00c3\u00b6", "oe", "\u00c3\u00bc", "ue", "\u00c3\u009f", "ss",
	)
	return replacer.Replace(strings.ToLower(strings.TrimSpace(objective)))
}
