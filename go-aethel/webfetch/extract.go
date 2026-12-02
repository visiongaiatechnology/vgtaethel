// STATUS: DIAMANT VGT SUPREME
package webfetch

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	xnhtml "golang.org/x/net/html"
)

// ═══════════════════════════════════════════════════════════════════════════
// EXTRACTION — turning a fetched body into something a model can reason about
// ═══════════════════════════════════════════════════════════════════════════
//
// Everything here is a pure function over bytes. There is no network access and no
// filesystem access in this file, which is what makes it testable against hostile
// input without a server.
//
// The governing rule is that the Content-Type header is a claim, not a fact. A server
// that announces text/html while sending JSON is common enough that trusting the
// header would silently feed the parser the wrong language. The body is measured.

// ContentKind classifies what was fetched.
type ContentKind string

const (
	KindHTML ContentKind = "html"
	KindJSON ContentKind = "json"
	KindXML  ContentKind = "xml"
	KindRSS  ContentKind = "rss"
	KindText ContentKind = "text"
)

// Bounds are hard ceilings. A zero field takes the package default, because a zero
// meaning "unlimited" is how a parser becomes a denial-of-service vector.
type Bounds struct {
	MaxTextRunes int
	MaxLinks     int
	MaxTables    int
	MaxTableRows int
	MaxTableCols int
	MaxFeedItems int
	MaxMetadata  int
	MaxJSONDepth int
}

// DefaultBounds matches DefaultPolicy so a caller that sets nothing still gets a
// bounded extraction.
func DefaultBounds() Bounds {
	return Bounds{
		MaxTextRunes: 200000,
		MaxLinks:     500,
		MaxTables:    20,
		MaxTableRows: 200,
		MaxTableCols: 30,
		MaxFeedItems: 100,
		MaxMetadata:  80,
		MaxJSONDepth: 32,
	}
}

func (b Bounds) normalized() Bounds {
	defaults := DefaultBounds()
	if b.MaxTextRunes <= 0 {
		b.MaxTextRunes = defaults.MaxTextRunes
	}
	if b.MaxLinks <= 0 {
		b.MaxLinks = defaults.MaxLinks
	}
	if b.MaxTables <= 0 {
		b.MaxTables = defaults.MaxTables
	}
	if b.MaxTableRows <= 0 {
		b.MaxTableRows = defaults.MaxTableRows
	}
	if b.MaxTableCols <= 0 {
		b.MaxTableCols = defaults.MaxTableCols
	}
	if b.MaxFeedItems <= 0 {
		b.MaxFeedItems = defaults.MaxFeedItems
	}
	if b.MaxMetadata <= 0 {
		b.MaxMetadata = defaults.MaxMetadata
	}
	if b.MaxJSONDepth <= 0 {
		b.MaxJSONDepth = defaults.MaxJSONDepth
	}
	return b
}

// Document is the extraction result. Every field is optional; which ones are filled
// depends on the kind.
type Document struct {
	Kind        ContentKind       `json:"kind"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description,omitempty"`
	SiteName    string            `json:"site_name,omitempty"`
	Language    string            `json:"language,omitempty"`
	Author      string            `json:"author,omitempty"`
	Published   string            `json:"published,omitempty"`
	Text        string            `json:"text,omitempty"`
	Links       []Link            `json:"links,omitempty"`
	Tables      []Table           `json:"tables,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	FeedItems   []FeedItem        `json:"feed_items,omitempty"`
	Structured  any               `json:"structured,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
}

// Link is an anchor with its resolved target.
type Link struct {
	URL  string `json:"url"`
	Text string `json:"text,omitempty"`
	Rel  string `json:"rel,omitempty"`
}

// Table is a rectangular extraction of an HTML table.
type Table struct {
	Headers []string   `json:"headers,omitempty"`
	Rows    [][]string `json:"rows"`
}

// FeedItem is one entry of an RSS or Atom feed.
type FeedItem struct {
	Title       string `json:"title,omitempty"`
	Link        string `json:"link,omitempty"`
	Description string `json:"description,omitempty"`
	Published   string `json:"published,omitempty"`
	GUID        string `json:"guid,omitempty"`
}

// skippedElements never contribute text. Their contents are markup, code, or
// document metadata rather than something a reader sees.
var skippedElements = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true,
	"svg": true, "iframe": true, "object": true, "canvas": true,
	// title is skipped for TEXT purposes only. It is read by the switch below before
	// this set is consulted, because its value is the page title rather than body copy.
	// head is deliberately NOT in this set: skipping it made title, meta and base
	// unreachable, which silently disabled all metadata extraction.
	"title": true,
}

// blockElements end a line of text when they close, so paragraphs do not run together.
var blockElements = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "header": true,
	"footer": true, "main": true, "aside": true, "nav": true, "li": true,
	"tr": true, "br": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"h5": true, "h6": true, "blockquote": true, "pre": true, "table": true,
	"ul": true, "ol": true, "dl": true, "dt": true, "dd": true, "figure": true,
	"figcaption": true, "form": true, "fieldset": true, "hr": true,
}

// Extract parses body according to the hint and the body itself.
func Extract(body []byte, contentTypeHint string, bounds Bounds) (Document, error) {
	bounds = bounds.normalized()
	if len(bytes.TrimSpace(body)) == 0 {
		return Document{Kind: KindText}, nil
	}

	switch DetectKind(body, contentTypeHint) {
	case KindJSON:
		return extractJSON(body, bounds)
	case KindRSS, KindXML:
		return extractFeed(body, bounds)
	default:
		return extractHTML(body, bounds)
	}
}

var (
	jsonLeading  = regexp.MustCompile(`^\s*[\{\[]`)
	xmlDeclStart = regexp.MustCompile(`^\s*<\?xml`)
	htmlMarkers  = []string{"<!doctype html", "<html", "<head", "<body", "<div", "<p>", "<span", "<meta "}
)

// DetectKind decides the kind from the body first and the hint second.
//
// The order is deliberate: a mislabelled body is far more damaging than a mislabelled
// hint, because parsing JSON as HTML yields a document with no text and no error, and
// the caller concludes the page was empty.
func DetectKind(body []byte, contentTypeHint string) ContentKind {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return KindText
	}

	// A leading brace or bracket is the strongest signal available and beats any
	// header, because a body that parses as JSON was almost certainly meant as JSON.
	if jsonLeading.Match(trimmed) && json.Valid(trimmed) {
		return KindJSON
	}

	head := trimmed
	if len(head) > 4096 {
		head = head[:4096]
	}
	lowered := strings.ToLower(string(head))

	if xmlDeclStart.Match(trimmed) || strings.HasPrefix(lowered, "<rss") ||
		strings.HasPrefix(lowered, "<feed") || strings.Contains(lowered, "<rss ") {
		if strings.Contains(lowered, "<rss") || strings.Contains(lowered, "<feed") ||
			strings.Contains(lowered, "<channel") || strings.Contains(lowered, "<entry") {
			return KindRSS
		}
		return KindXML
	}
	for _, marker := range htmlMarkers {
		if strings.Contains(lowered, marker) {
			return KindHTML
		}
	}

	mediaType := contentTypeMediaType(contentTypeHint)
	switch {
	case strings.Contains(mediaType, "json"):
		return KindJSON
	case strings.Contains(mediaType, "html"):
		return KindHTML
	case strings.Contains(mediaType, "rss"), strings.Contains(mediaType, "atom"):
		return KindRSS
	case strings.Contains(mediaType, "xml"):
		return KindXML
	}
	// An unqualified angle bracket at the start is XML-ish; anything else is text.
	if strings.HasPrefix(strings.TrimSpace(lowered), "<") {
		return KindXML
	}
	return KindText
}

// ─── HTML ──────────────────────────────────────────────────────────────────

func extractHTML(body []byte, bounds Bounds) (Document, error) {
	// html.Parse builds a tree for anything, including fragments, and does not fail on
	// malformed markup. The error return exists for the reader, which is why the tree
	// is used even when parsing reports a problem.
	root, parseErr := xnhtml.Parse(bytes.NewReader(body))
	if root == nil {
		if parseErr != nil {
			return Document{}, errors.New("webfetch: document could not be parsed")
		}
		return Document{Kind: KindHTML}, nil
	}

	document := Document{Kind: KindHTML, Metadata: map[string]string{}}
	var textBuilder strings.Builder
	baseHref := ""

	var walk func(node *xnhtml.Node, depth int)
	walk = func(node *xnhtml.Node, depth int) {
		// Depth ceiling: a hostile document can nest deeply enough to exhaust the
		// stack, and the content that far down is never worth reading.
		if depth > 256 {
			return
		}
		if node.Type == xnhtml.CommentNode {
			return
		}
		if node.Type == xnhtml.ElementNode {
			name := strings.ToLower(node.Data)
			// Extraction runs first. The skip set below suppresses TEXT, and an element
			// whose value is metadata rather than prose — title, in particular — has to
			// be read before that suppression applies.
			switch name {
			case "title":
				if document.Title == "" {
					document.Title = collapseWhitespace(nodeText(node))
				}
			case "h1":
				if document.Title == "" {
					if candidate := collapseWhitespace(nodeText(node)); candidate != "" {
						document.Title = candidate
					}
				}
			case "html":
				document.Language = strings.TrimSpace(attrValue(node, "lang"))
			case "base":
				if baseHref == "" {
					baseHref = strings.TrimSpace(attrValue(node, "href"))
				}
			case "meta":
				applyMeta(&document, node, bounds)
			case "a":
				collectLink(&document, node, baseHref, bounds)
			case "table":
				collectTable(&document, node, bounds)
			case "time":
				if document.Published == "" {
					document.Published = strings.TrimSpace(attrValue(node, "datetime"))
				}
			}
			if skippedElements[name] {
				// Contributes no text and no descendants: script bodies, stylesheets and
				// the document title are not something a reader sees in the page.
				return
			}
			if blockElements[name] && textBuilder.Len() > 0 {
				textBuilder.WriteString("\n")
			}
		}

		if node.Type == xnhtml.TextNode {
			if value := node.Data; strings.TrimSpace(value) != "" {
				textBuilder.WriteString(value)
				textBuilder.WriteString(" ")
			}
		}

		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child, depth+1)
		}

		if node.Type == xnhtml.ElementNode && blockElements[strings.ToLower(node.Data)] {
			textBuilder.WriteString("\n")
		}
	}
	walk(root, 0)

	text, truncated := normalizeAndClamp(textBuilder.String(), bounds.MaxTextRunes)
	document.Text = text
	document.Truncated = truncated
	if len(document.Metadata) == 0 {
		document.Metadata = nil
	}
	return document, nil
}

// applyMeta records a meta tag. OpenGraph and Twitter card values are kept alongside
// plain name/content pairs because they are the metadata a modern page actually
// carries; a page with no <meta name="description"> usually has og:description.
func applyMeta(document *Document, node *xnhtml.Node, bounds Bounds) {
	key := strings.TrimSpace(attrValue(node, "name"))
	if key == "" {
		key = strings.TrimSpace(attrValue(node, "property"))
	}
	if key == "" {
		key = strings.TrimSpace(attrValue(node, "itemprop"))
	}
	key = strings.ToLower(key)
	content := strings.TrimSpace(attrValue(node, "content"))
	if key == "" || content == "" {
		return
	}

	switch key {
	case "description", "og:description", "twitter:description":
		if document.Description == "" {
			document.Description = content
		}
	case "og:site_name", "application-name":
		if document.SiteName == "" {
			document.SiteName = content
		}
	case "author", "article:author", "og:article:author":
		if document.Author == "" {
			document.Author = content
		}
	case "article:published_time", "og:article:published_time", "date", "datepublished":
		if document.Published == "" {
			document.Published = content
		}
	}

	if document.Metadata == nil {
		document.Metadata = map[string]string{}
	}
	if len(document.Metadata) < bounds.MaxMetadata {
		if _, exists := document.Metadata[key]; !exists {
			document.Metadata[key] = clampRunes(content, 512)
		}
	}
}

// collectLink records an anchor. Non-navigational schemes and same-page fragments are
// dropped: they are not destinations, and keeping them would inflate the link list a
// caller uses to decide what to read next.
func collectLink(document *Document, node *xnhtml.Node, baseHref string, bounds Bounds) {
	if len(document.Links) >= bounds.MaxLinks {
		return
	}
	href := strings.TrimSpace(attrValue(node, "href"))
	if href == "" {
		return
	}
	lowered := strings.ToLower(href)
	for _, prefix := range []string{"javascript:", "mailto:", "tel:", "data:", "about:", "blob:"} {
		if strings.HasPrefix(lowered, prefix) {
			return
		}
	}
	if strings.HasPrefix(href, "#") {
		return
	}
	resolved := href
	if baseHref != "" && !strings.Contains(href, "://") {
		resolved = joinURL(baseHref, href)
	}
	for _, existing := range document.Links {
		if existing.URL == resolved {
			return
		}
	}
	document.Links = append(document.Links, Link{
		URL:  resolved,
		Text: clampRunes(collapseWhitespace(nodeText(node)), 300),
		Rel:  strings.TrimSpace(attrValue(node, "rel")),
	})
}

// collectTable extracts a table into a rectangle.
//
// colspan and rowspan are honoured by repeating the value across the columns it
// covers. Dropping the span instead would shift every following cell one column left,
// which silently misaligns a data table — the columns would still look plausible and
// be wrong.
func collectTable(document *Document, node *xnhtml.Node, bounds Bounds) {
	if len(document.Tables) >= bounds.MaxTables {
		return
	}
	table := Table{Rows: [][]string{}}
	for row := node.FirstChild; row != nil; row = row.NextSibling {
		if row.Type != xnhtml.ElementNode {
			continue
		}
		switch strings.ToLower(row.Data) {
		case "thead", "tbody", "tfoot":
			for inner := row.FirstChild; inner != nil; inner = inner.NextSibling {
				if inner.Type == xnhtml.ElementNode && strings.EqualFold(inner.Data, "tr") {
					appendTableRow(&table, inner, bounds)
				}
			}
		case "tr":
			appendTableRow(&table, row, bounds)
		case "caption":
			if document.Title == "" {
				document.Title = collapseWhitespace(nodeText(row))
			}
		}
	}

	if len(table.Rows) == 0 && len(table.Headers) == 0 {
		return
	}
	document.Tables = append(document.Tables, table)
}
