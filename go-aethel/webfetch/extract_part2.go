package webfetch

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode"

	xnhtml "golang.org/x/net/html"
)

func appendTableRow(table *Table, row *xnhtml.Node, bounds Bounds) {
	if len(table.Rows) >= bounds.MaxTableRows {
		return
	}
	cells := make([]string, 0, 8)
	isHeaderRow := table.Headers == nil && len(table.Rows) == 0
	for cell := row.FirstChild; cell != nil; cell = cell.NextSibling {
		if cell.Type != xnhtml.ElementNode {
			continue
		}
		name := strings.ToLower(cell.Data)
		if name != "td" && name != "th" {
			continue
		}
		if name != "th" {
			isHeaderRow = false
		}
		value := clampRunes(collapseWhitespace(nodeText(cell)), 500)
		span := 1
		if raw := strings.TrimSpace(attrValue(cell, "colspan")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 1 && parsed <= 64 {
				span = parsed
			}
		}
		for repeat := 0; repeat < span && len(cells) < bounds.MaxTableCols; repeat++ {
			cells = append(cells, value)
		}
		if len(cells) >= bounds.MaxTableCols {
			break
		}
	}
	if len(cells) == 0 {
		return
	}
	if isHeaderRow {
		table.Headers = cells
		return
	}
	table.Rows = append(table.Rows, cells)
}

// ─── JSON ──────────────────────────────────────────────────────────────────

func extractJSON(body []byte, bounds Bounds) (Document, error) {
	var decoded any
	// A depth guard is applied by decoding with UseNumber and then measuring the
	// result, because encoding/json has no depth limit of its own and a deeply nested
	// document is a stack-exhaustion vector.
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return Document{}, errors.New("webfetch: response is not valid JSON")
	}
	// Exactly one JSON value is accepted; trailing content means the body is not the
	// document it claims to be.
	if _, err := decoder.Token(); err != io.EOF {
		return Document{}, errors.New("webfetch: response contains trailing data after the JSON value")
	}
	if jsonExceedsDepth(decoded, bounds.MaxJSONDepth) {
		return Document{}, errors.New("webfetch: JSON nesting exceeds the depth ceiling")
	}

	document := Document{Kind: KindJSON, Structured: decoded}
	document.Text = describeJSON(decoded, 0, bounds.MaxJSONDepth)
	document.Text, document.Truncated = normalizeAndClamp(document.Text, bounds.MaxTextRunes)
	return document, nil
}

// jsonExceedsDepth walks the decoded value to a bounded depth. It returns true as soon
// as the ceiling is passed rather than measuring the whole structure, so a hostile
// document costs the walk only as far as the limit.
func jsonExceedsDepth(value any, limit int) bool {
	return jsonDepthExceeds(value, limit, 0)
}

func jsonDepthExceeds(value any, limit, depth int) bool {
	if depth > limit {
		return true
	}
	switch typed := value.(type) {
	case map[string]any:
		for _, nested := range typed {
			if jsonDepthExceeds(nested, limit, depth+1) {
				return true
			}
		}
	case []any:
		for _, nested := range typed {
			if jsonDepthExceeds(nested, limit, depth+1) {
				return true
			}
		}
	}
	return false
}

// describeJSON renders the shape of a JSON document in prose.
//
// A caller that only shows Text still has to learn something useful from an API
// response, so this reports keys and sizes rather than dumping the payload. Dumping
// would be unbounded and would bury the structure that matters.
func describeJSON(value any, depth, limit int) string {
	if depth > limit {
		return "…"
	}
	switch typed := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		// Sorted so the same response always describes itself the same way; a map
		// iteration order would make the digest differ between identical fetches.
		sort.Strings(keys)
		var builder strings.Builder
		builder.WriteString("JSON-Objekt mit ")
		builder.WriteString(strconv.Itoa(len(keys)))
		builder.WriteString(" Feldern: ")
		builder.WriteString(strings.Join(keys, ", "))
		builder.WriteString("\n")
		for _, key := range keys {
			rendered := describeJSON(typed[key], depth+1, limit)
			if rendered == "" {
				continue
			}
			builder.WriteString("- ")
			builder.WriteString(key)
			builder.WriteString(": ")
			builder.WriteString(strings.ReplaceAll(rendered, "\n", " "))
			builder.WriteString("\n")
		}
		return strings.TrimRight(builder.String(), "\n")
	case []any:
		var builder strings.Builder
		builder.WriteString("JSON-Array mit ")
		builder.WriteString(strconv.Itoa(len(typed)))
		builder.WriteString(" Elementen")
		if len(typed) > 0 {
			builder.WriteString("; erstes Element: ")
			builder.WriteString(describeJSON(typed[0], depth+1, limit))
		}
		return builder.String()
	case json.Number:
		return typed.String()
	case string:
		return clampRunes(typed, 200)
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case nil:
		return "null"
	default:
		return ""
	}
}

// ─── XML, RSS, Atom ────────────────────────────────────────────────────────

// feedDocument mirrors both RSS and Atom in one shape so one decoder handles them.
type feedDocument struct {
	XMLName xml.Name `xml:"-"`
	Channel struct {
		Title       string `xml:"title"`
		Description string `xml:"description"`
		Items       []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
			Content     string `xml:"encoded"`
			PubDate     string `xml:"pubDate"`
			GUID        string `xml:"guid"`
		} `xml:"item"`
	} `xml:"channel"`
	Entries []struct {
		Title     string `xml:"title"`
		Summary   string `xml:"summary"`
		Content   string `xml:"content"`
		Published string `xml:"published"`
		Updated   string `xml:"updated"`
		ID        string `xml:"id"`
		Links     []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
	Title string `xml:"title"`
}

func extractFeed(body []byte, bounds Bounds) (Document, error) {
	// encoding/xml does not resolve external entities, and this decoder is not given
	// an Entity map, so a document declaring its own entities cannot expand them into
	// memory. The declaration itself is read as an ordinary directive and discarded.
	decoder := xml.NewDecoder(bytes.NewReader(body))
	decoder.Strict = false
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		// Unknown charsets are read as-is rather than fetched or converted; fetching a
		// charset would turn a document into a second network request.
		return input, nil
	}

	var feed feedDocument
	if err := decoder.Decode(&feed); err != nil {
		// Not a feed. Fall back to a text digest rather than failing the whole fetch:
		// an XML document that is not RSS is still content the caller asked for.
		text, truncated := normalizeAndClamp(string(body), bounds.MaxTextRunes)
		return Document{Kind: KindXML, Text: text, Truncated: truncated}, nil
	}

	document := Document{Kind: KindRSS, Metadata: map[string]string{}}
	channelTitle := strings.TrimSpace(feed.Channel.Title)
	if channelTitle == "" {
		channelTitle = strings.TrimSpace(feed.Title)
	}
	document.Title = channelTitle
	document.Description = collapseWhitespace(feed.Channel.Description)

	for _, item := range feed.Channel.Items {
		if len(document.FeedItems) >= bounds.MaxFeedItems {
			document.Truncated = true
			break
		}
		document.FeedItems = append(document.FeedItems, FeedItem{
			Title:       collapseWhitespace(item.Title),
			Link:        strings.TrimSpace(item.Link),
			Description: clampRunes(collapseWhitespace(firstNonEmpty(item.Description, item.Content)), 600),
			Published:   strings.TrimSpace(item.PubDate),
			GUID:        strings.TrimSpace(item.GUID),
		})
	}
	for _, entry := range feed.Entries {
		if len(document.FeedItems) >= bounds.MaxFeedItems {
			document.Truncated = true
			break
		}
		link := ""
		for _, candidate := range entry.Links {
			if candidate.Rel == "" || candidate.Rel == "alternate" {
				link = strings.TrimSpace(candidate.Href)
				break
			}
		}
		if link == "" && len(entry.Links) > 0 {
			link = strings.TrimSpace(entry.Links[0].Href)
		}
		document.FeedItems = append(document.FeedItems, FeedItem{
			Title:       collapseWhitespace(entry.Title),
			Link:        link,
			Description: clampRunes(collapseWhitespace(firstNonEmpty(entry.Summary, entry.Content)), 600),
			Published:   strings.TrimSpace(firstNonEmpty(entry.Published, entry.Updated)),
			GUID:        strings.TrimSpace(entry.ID),
		})
	}

	if len(document.FeedItems) == 0 {
		text, truncated := normalizeAndClamp(string(body), bounds.MaxTextRunes)
		document.Kind = KindXML
		document.Text = text
		document.Truncated = truncated
		document.Metadata = nil
		return document, nil
	}

	var builder strings.Builder
	if document.Title != "" {
		builder.WriteString(document.Title)
		builder.WriteString("\n\n")
	}
	for index, item := range document.FeedItems {
		title := item.Title
		if title == "" {
			title = item.Link
		}
		builder.WriteString(strconv.Itoa(index + 1))
		builder.WriteString(". ")
		builder.WriteString(title)
		if item.Published != "" {
			builder.WriteString(" (")
			builder.WriteString(item.Published)
			builder.WriteString(")")
		}
		builder.WriteString("\n")
		if item.Description != "" {
			builder.WriteString("   ")
			builder.WriteString(item.Description)
			builder.WriteString("\n")
		}
	}
	document.Text, document.Truncated = normalizeAndClamp(builder.String(), bounds.MaxTextRunes)
	if len(document.Metadata) == 0 {
		document.Metadata = nil
	}
	return document, nil
}

// ─── shared helpers ────────────────────────────────────────────────────────

func nodeText(node *xnhtml.Node) string {
	if node == nil {
		return ""
	}
	var builder strings.Builder
	// isRoot matters: the skip set suppresses descendant content, but it must not
	// suppress the node this was called on. Reading a title through nodeText would
	// otherwise return nothing, because title is itself in the skip set — which is
	// exactly how the title extraction broke once already.
	var walk func(current *xnhtml.Node, depth int, isRoot bool)
	walk = func(current *xnhtml.Node, depth int, isRoot bool) {
		if depth > 128 {
			return
		}
		if current.Type == xnhtml.TextNode {
			builder.WriteString(current.Data)
			builder.WriteString(" ")
		}
		if !isRoot && current.Type == xnhtml.ElementNode && skippedElements[strings.ToLower(current.Data)] {
			return
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child, depth+1, false)
		}
	}
	walk(node, 0, true)
	return builder.String()
}

func attrValue(node *xnhtml.Node, key string) string {
	for _, attribute := range node.Attr {
		if strings.EqualFold(attribute.Key, key) {
			return attribute.Val
		}
	}
	return ""
}

// collapseWhitespace normalises runs of whitespace and decodes HTML entities, which
// html.Parse leaves in text nodes.
func collapseWhitespace(value string) string {
	value = html.UnescapeString(value)
	return strings.Join(strings.FieldsFunc(value, unicode.IsSpace), " ")
}

// normalizeAndClamp collapses whitespace, bounds the result by runes, and reports
// whether it cut. It never splits a rune, so a multi-byte character cannot become a
// replacement character at the boundary.
func normalizeAndClamp(value string, maxRunes int) (string, bool) {
	cleaned := collapseWhitespace(value)
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned, false
	}
	return string(runes[:maxRunes]), true
}

func clampRunes(value string, maxRunes int) string {
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// joinURL resolves a relative reference against a base. It is deliberately minimal:
// the fetcher's validator has already established that the base is a public HTTPS URL,
// and this only needs to combine the two without introducing a scheme-relative escape.
func joinURL(base, reference string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasPrefix(reference, "/") {
		if index := strings.Index(base, "://"); index >= 0 {
			authorityEnd := strings.Index(base[index+3:], "/")
			if authorityEnd < 0 {
				return base + reference
			}
			return base[:index+3+authorityEnd] + reference
		}
	}
	return base + "/" + reference
}
