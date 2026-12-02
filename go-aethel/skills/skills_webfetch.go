// STATUS: DIAMANT VGT SUPREME
package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go-aethel/security"
	"go-aethel/webfetch"
)

// ═══════════════════════════════════════════════════════════════════════════
// WEB FETCH CAPABILITY
// ═══════════════════════════════════════════════════════════════════════════
//
// Two skills, because there are two genuinely different jobs:
//
//	web_fetch     read the pages the operator named
//	web_research  read the pages the operator described, starting from a site
//
// They are separate rather than one skill with a mode flag because the second can
// consume a page budget the first never needs, and a caller should have to say so.
//
// Both are classified RiskLow: they read public documents and change nothing. The
// protection is not in the label, it is in webfetch itself — the URL is validated
// before the request, every redirect is re-validated, the resolved address is checked
// before a socket opens, and every ceiling is explicit.

const (
	// webFetchMaxURLs caps a multi-URL request. Comparing three pages is a normal
	// question; comparing thirty is a crawl wearing a different name.
	webFetchMaxURLs = 6
	// webFetchTextBudget bounds what is handed back to the model per request. The
	// extractor bound is per document; this one is for the whole answer, so six large
	// pages cannot add up to a context overflow.
	webFetchTextBudget = 60000
)

// WebFetchArgs is the request shape for a direct read.
type WebFetchArgs struct {
	// URL is a single address. URLs takes precedence when both are given.
	URL string `json:"url,omitempty"`
	// URLs reads several pages in one call, which is what "compare these three sites"
	// needs: one tool round trip instead of three.
	URLs []string `json:"urls,omitempty"`
	// IncludeLinks adds the page's links to the result. Off by default because a
	// navigation menu is noise unless the caller is looking for where to go next.
	IncludeLinks bool `json:"include_links,omitempty"`
	// IncludeTables adds extracted tables.
	IncludeTables bool `json:"include_tables,omitempty"`
}

// WebFetchSkill retrieves one or more named URLs.
type WebFetchSkill struct{}

func (s *WebFetchSkill) Name() string { return "web_fetch" }
func (s *WebFetchSkill) Description() string {
	return "Ruft eine oder mehrere oeffentliche Web-URLs ab und liefert den extrahierten Inhalt: Titel, Metadaten, sichtbaren Text, optional Links und Tabellen. Versteht HTML, JSON, XML, RSS/Atom und Klartext. Nutze dieses Tool fuer 'Analysiere diese URL', 'Lies diese Seite', 'Vergleiche diese Webseiten'. Fuer das Verfolgen von Unterseiten einer Website nutze stattdessen web_research."
}
func (s *WebFetchSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *WebFetchSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"url": map[string]interface{}{
				"type":        "string",
				"description": "Eine oeffentliche HTTPS-URL, zum Beispiel https://example.com/docs",
			},
			"urls": map[string]interface{}{
				"type":        "array",
				"items":       map[string]interface{}{"type": "string"},
				"description": "Mehrere URLs in einem Aufruf, maximal 6. Fuer Vergleiche zwischen Seiten.",
			},
			"include_links": map[string]interface{}{
				"type":        "boolean",
				"description": "Links der Seite mitliefern. Standard false.",
			},
			"include_tables": map[string]interface{}{
				"type":        "boolean",
				"description": "Tabellen der Seite mitliefern. Standard false.",
			},
		},
	}
}

func (s *WebFetchSkill) Execute(args json.RawMessage) (string, error) {
	var input WebFetchArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("ungueltige Web-Abrufanfrage")
	}

	targets := collectTargets(input)
	if len(targets) == 0 {
		return "", errors.New("keine URL angegeben")
	}
	if len(targets) > webFetchMaxURLs {
		return "", fmt.Errorf("zu viele URLs: %d angegeben, hoechstens %d erlaubt", len(targets), webFetchMaxURLs)
	}

	// The skill interface carries no context, so the bound is applied here. Without
	// it a hanging host would hold the tool call open indefinitely.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	fetcher := webfetch.NewFetcher(webfetch.DefaultPolicy())
	provenance := webfetch.NewProvenance()

	var builder strings.Builder
	failures := 0
	for _, target := range targets {
		result, err := fetcher.Fetch(ctx, target)
		if err != nil {
			// One unreachable page must not discard the pages that did load: a
			// comparison of three sources is still useful when one is offline. The
			// failure is stated rather than hidden, so a thin answer is visibly thin.
			failures++
			fmt.Fprintf(&builder, "## %s\n\nNicht abrufbar: %s\n\n", target, safeReason(err))
			continue
		}
		provenance.Record(result, 0)
		renderDocument(&builder, result, input.IncludeLinks, input.IncludeTables)
	}

	if provenance.Len() == 0 {
		return "", fmt.Errorf("keine der %d angegebenen Seiten konnte abgerufen werden", len(targets))
	}
	if citation := provenance.Citation(); citation != "" {
		builder.WriteString("\n")
		builder.WriteString(citation)
	}
	if failures > 0 {
		fmt.Fprintf(&builder, "\nHinweis: %d von %d Seiten waren nicht abrufbar.\n", failures, len(targets))
	}

	return clampText(builder.String(), webFetchTextBudget), nil
}

// WebResearchArgs is the request shape for a bounded crawl.
type WebResearchArgs struct {
	// URL is the page to start from.
	URL string `json:"url"`
	// Topic, when given, keeps the crawl on pages whose URL or anchor text mentions it.
	// Without it the crawl follows every same-site link within its budget.
	Topic string `json:"topic,omitempty"`
	// MaxPages and MaxDepth lower the ceilings. They can only reduce the default, and
	// the capability clamps anything above it: a caller must not be able to talk the
	// system into a larger crawl than the policy allows.
	MaxPages int `json:"max_pages,omitempty"`
	MaxDepth int `json:"max_depth,omitempty"`
	// AllowOffSite leaves the starting host. Defaults to false and is a deliberate act.
	AllowOffSite bool `json:"allow_off_site,omitempty"`
}

// WebResearchSkill follows a bounded set of subpages from a starting page.
type WebResearchSkill struct{}

func (s *WebResearchSkill) Name() string { return "web_research" }
func (s *WebResearchSkill) Description() string {
	return "Verfolgt von einer Startseite aus begrenzt deren Unterseiten und sammelt die Inhalte ein. Nutze dieses Tool fuer 'Sammle von dieser Website alle relevanten Informationen zu Thema X' oder 'Lies die Dokumentation auf dieser Seite und den relevanten Unterseiten'. Grenzen fuer Seitenzahl und Tiefe sind fest verdrahtet und koennen nur verringert werden."
}
func (s *WebResearchSkill) RiskLevel() security.RiskLevel { return security.RiskLow }
func (s *WebResearchSkill) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"url": map[string]interface{}{
				"type":        "string",
				"description": "Startseite als oeffentliche HTTPS-URL",
			},
			"topic": map[string]interface{}{
				"type":        "string",
				"description": "Thema, auf das die verfolgten Unterseiten eingegrenzt werden. Ohne Angabe werden alle Links innerhalb des Budgets verfolgt.",
			},
			"max_pages": map[string]interface{}{
				"type":        "integer",
				"description": "Obergrenze fuer die Anzahl abgerufener Seiten. Nur Verringerung gegenueber dem Standard.",
			},
			"max_depth": map[string]interface{}{
				"type":        "integer",
				"description": "Obergrenze fuer die Linktiefe ab der Startseite. Nur Verringerung gegenueber dem Standard.",
			},
			"allow_off_site": map[string]interface{}{
				"type":        "boolean",
				"description": "Verlaesst den Start-Host. Standard false.",
			},
		},
		"required": []string{"url"},
	}
}

func (s *WebResearchSkill) Execute(args json.RawMessage) (string, error) {
	var input WebResearchArgs
	if err := json.Unmarshal(args, &input); err != nil {
		return "", errors.New("ungueltige Rechercheanfrage")
	}
	if strings.TrimSpace(input.URL) == "" {
		return "", errors.New("keine Start-URL angegeben")
	}

	policy := webfetch.DefaultCrawlPolicy()
	policy.AllowOffSite = input.AllowOffSite
	// Clamp downward only. A larger crawl than the default is a policy change, not a
	// tool argument.
	if input.MaxPages > 0 && input.MaxPages < policy.MaxPages {
		policy.MaxPages = input.MaxPages
	}
	if input.MaxDepth > 0 && input.MaxDepth < policy.MaxDepth {
		policy.MaxDepth = input.MaxDepth
	}
	if topic := strings.TrimSpace(input.Topic); topic != "" {
		policy.LinkFilter = topicLinkFilter(topic)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	fetcher := webfetch.NewFetcher(webfetch.DefaultPolicy())
	report, err := fetcher.Crawl(ctx, input.URL, policy)
	if err != nil && len(report.Pages) == 0 {
		return "", fmt.Errorf("Recherche konnte nicht gestartet werden: %s", safeReason(err))
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "# Recherche ab %s\n\n", input.URL)
	if topic := strings.TrimSpace(input.Topic); topic != "" {
		fmt.Fprintf(&builder, "Thema: %s\n\n", topic)
	}
	fmt.Fprintf(&builder, "%d Seite(n) gelesen.\n\n", len(report.Pages))
	for _, page := range report.Pages {
		renderDocument(&builder, page, false, true)
	}

	if len(report.Failures) > 0 {
		builder.WriteString("\n## Nicht abrufbar\n\n")
		for _, failure := range report.Failures {
			fmt.Fprintf(&builder, "- %s (%s)\n", failure.URL, failure.Reason)
		}
	}
	if report.Truncated {
		// A truncated crawl that reports itself as complete is worse than a failed
		// one, because the answer built on it looks confident.
		builder.WriteString("\nHinweis: Die Recherche wurde durch eine Grenze beendet und ist nicht vollstaendig.\n")
	}
	if citation := report.Provenance.Citation(); citation != "" {
		builder.WriteString("\n")
		builder.WriteString(citation)
	}

	return clampText(builder.String(), webFetchTextBudget*2), nil
}

// topicLinkFilter keeps the crawl on links that mention the topic. The match is
// case-insensitive and applies to the URL and the anchor text, which is what makes
// "collect everything about X on this site" tractable without a search index.
func topicLinkFilter(topic string) func(string, string) bool {
	needle := strings.ToLower(strings.TrimSpace(topic))
	return func(target, text string) bool {
		return strings.Contains(strings.ToLower(target), needle) ||
			strings.Contains(strings.ToLower(text), needle)
	}
}

// collectTargets merges the single-URL and multi-URL forms, keeping order and
// dropping blanks and duplicates so the same page is not read twice in one call.
func collectTargets(input WebFetchArgs) []string {
	seen := make(map[string]bool)
	targets := make([]string, 0, len(input.URLs)+1)
	appendTarget := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || seen[trimmed] {
			return
		}
		seen[trimmed] = true
		targets = append(targets, trimmed)
	}
	appendTarget(input.URL)
	for _, candidate := range input.URLs {
		appendTarget(candidate)
	}
	return targets
}

// renderDocument writes one retrieved page. It states the final URL whenever a
// redirect moved the request, because a citation that names the requested address
// rather than the one that answered is wrong.
func renderDocument(builder *strings.Builder, result webfetch.Result, includeLinks, includeTables bool) {
	title := strings.TrimSpace(result.Document.Title)
	if title == "" {
		title = result.URL
	}
	fmt.Fprintf(builder, "## %s\n\n", title)
	fmt.Fprintf(builder, "- URL: %s\n", result.URL)
	if result.URL != result.RequestedURL {
		fmt.Fprintf(builder, "- Angefordert: %s (umgeleitet)\n", result.RequestedURL)
	}
	fmt.Fprintf(builder, "- Typ: %s\n", result.Document.Kind)
	if result.Document.SiteName != "" {
		fmt.Fprintf(builder, "- Seite: %s\n", result.Document.SiteName)
	}
	if result.Document.Published != "" {
		fmt.Fprintf(builder, "- Veroeffentlicht: %s\n", result.Document.Published)
	}
	fmt.Fprintf(builder, "- Abgerufen: %s\n\n", result.FetchedAt.Format("2006-01-02 15:04 UTC"))

	if result.NeedsBrowser {
		builder.WriteString("Hinweis: Diese Seite liefert ohne JavaScript kaum sichtbaren Text. ")
		builder.WriteString("Der Inhalt ist moeglicherweise unvollstaendig.\n\n")
	}

	if text := strings.TrimSpace(result.Document.Text); text != "" {
		builder.WriteString(text)
		builder.WriteString("\n\n")
	}
	if result.Document.Truncated {
		builder.WriteString("(Der Text wurde an der Groessengrenze abgeschnitten.)\n\n")
	}

	if includeTables {
		for index, table := range result.Document.Tables {
			fmt.Fprintf(builder, "### Tabelle %d\n\n", index+1)
			if len(table.Headers) > 0 {
				builder.WriteString("| " + strings.Join(table.Headers, " | ") + " |\n")
				builder.WriteString("|" + strings.Repeat(" --- |", len(table.Headers)) + "\n")
			}
			for _, row := range table.Rows {
				builder.WriteString("| " + strings.Join(row, " | ") + " |\n")
			}
			builder.WriteString("\n")
		}
	}

	if includeLinks && len(result.Document.Links) > 0 {
		builder.WriteString("### Links\n\n")
		for _, link := range result.Document.Links {
			if strings.TrimSpace(link.Text) == "" {
				fmt.Fprintf(builder, "- %s\n", link.URL)
				continue
			}
			fmt.Fprintf(builder, "- [%s](%s)\n", strings.TrimSpace(link.Text), link.URL)
		}
		builder.WriteString("\n")
	}
}

// safeReason turns an error into a short, non-disclosing explanation. Transport
// errors name hosts and resolved addresses, which must not be echoed to a model or
// through it to an operator.
func safeReason(err error) string {
	switch {
	case errors.Is(err, webfetch.ErrNotPublicURL):
		return "Adresse ist keine oeffentliche HTTPS-URL"
	case errors.Is(err, webfetch.ErrResponseTooLarge):
		return "Antwort ueberschreitet die Groessengrenze"
	case errors.Is(err, context.DeadlineExceeded):
		return "Zeitlimit ueberschritten"
	case errors.Is(err, context.Canceled):
		return "abgebrochen"
	default:
		return "Quelle nicht erreichbar"
	}
}

// clampText bounds the total returned text. It works on runes so a multi-byte
// character is never cut in half, and it says so when it truncates.
func clampText(value string, maxRunes int) string {
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes]) + "\n\n(Die Ausgabe wurde an der Groessengrenze gekuerzt.)\n"
}
