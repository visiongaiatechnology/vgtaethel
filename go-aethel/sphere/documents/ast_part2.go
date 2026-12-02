package documents

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	xhtml "golang.org/x/net/html"

	"go-aethel/sphere"
)

// Render serialises the tree back to HTML.
//
// A tree that fails Validate renders as an empty string rather than as something
// half-formed: markup no reader can interpret is worse than none, and an empty result is
// visibly wrong where malformed markup is subtly wrong.
func Render(node *DocNode) (string, error) {
	if err := node.Validate(); err != nil {
		return "", err
	}
	var builder strings.Builder
	renderInto(&builder, node)
	return builder.String(), nil
}

// MustRender is Render for content this package produced itself, where a failure is a bug
// rather than bad input.
func MustRender(node *DocNode) string {
	rendered, err := Render(node)
	if err != nil {
		return ""
	}
	return rendered
}

func renderInto(builder *strings.Builder, node *DocNode) {
	switch node.Type {
	case NodeRoot:
		renderBlocks(builder, node.Children)
	case NodeParagraph:
		builder.WriteString("<p>")
		renderInlines(builder, node.Children)
		builder.WriteString("</p>")
	case NodeHeading:
		level := node.headingLevel()
		fmt.Fprintf(builder, "<h%d>", level)
		renderInlines(builder, node.Children)
		fmt.Fprintf(builder, "</h%d>", level)
	case NodeList:
		tag := "ul"
		if node.ordered() {
			tag = "ol"
		}
		builder.WriteString("<" + tag + ">")
		renderBlocks(builder, node.Children)
		builder.WriteString("</" + tag + ">")
	case NodeListItem:
		builder.WriteString("<li>")
		renderBlocks(builder, node.Children)
		builder.WriteString("</li>")
	case NodeQuote:
		builder.WriteString("<blockquote>")
		renderBlocks(builder, node.Children)
		builder.WriteString("</blockquote>")
	case NodeCodeBlock:
		builder.WriteString("<pre><code>")
		builder.WriteString(escapeHTML(node.Text))
		builder.WriteString("</code></pre>")
	case NodeTable:
		builder.WriteString("<table>")
		renderBlocks(builder, node.Children)
		builder.WriteString("</table>")
	case NodeTableRow:
		builder.WriteString("<tr>")
		renderBlocks(builder, node.Children)
		builder.WriteString("</tr>")
	case NodeTableCell:
		tag := "td"
		if node.Attrs["header"] == "true" {
			tag = "th"
		}
		builder.WriteString("<" + tag + ">")
		renderInlines(builder, node.Children)
		builder.WriteString("</" + tag + ">")
	case NodeRule:
		builder.WriteString("<hr>")
	case NodeImage:
		builder.WriteString(`<img src="` + escapeHTML(node.Attrs["src"]) + `"`)
		if alt := node.Attrs["alt"]; alt != "" {
			builder.WriteString(` alt="` + escapeHTML(alt) + `"`)
		}
		builder.WriteString(">")
	case NodeText:
		renderText(builder, node)
	}
}

func renderBlocks(builder *strings.Builder, nodes []*DocNode) {
	for _, node := range nodes {
		renderInto(builder, node)
	}
}

func renderInlines(builder *strings.Builder, nodes []*DocNode) {
	for _, node := range nodes {
		renderInto(builder, node)
	}
}

func renderText(builder *strings.Builder, node *DocNode) {
	// Marks are applied in a fixed order so the same tree always renders identically.
	marks := sortedMarks(node.Marks)

	for _, mark := range marks {
		if mark.Type == MarkLink {
			builder.WriteString(`<a href="` + escapeHTML(mark.Value) + `">`)
			continue
		}
		builder.WriteString(markOpen[mark.Type])
	}

	builder.WriteString(escapeHTML(node.Text))

	for index := len(marks) - 1; index >= 0; index-- {
		if marks[index].Type == MarkLink {
			builder.WriteString("</a>")
			continue
		}
		builder.WriteString(markClose[marks[index].Type])
	}
}

var markOrder = []MarkType{MarkLink, MarkBold, MarkItalic, MarkUnderline, MarkStrike, MarkCode}

func sortedMarks(marks []Mark) []Mark {
	if len(marks) < 2 {
		return marks
	}
	out := append([]Mark(nil), marks...)
	sort.SliceStable(out, func(i, j int) bool {
		return markRank(out[i].Type) < markRank(out[j].Type)
	})
	return out
}

func markRank(mark MarkType) int {
	for index, candidate := range markOrder {
		if candidate == mark {
			return index
		}
	}
	return len(markOrder)
}

// ── Helpers ─────────────────────────────────────────────────────────────────────────────

func addMark(marks []Mark, mark Mark) []Mark {
	for _, existing := range marks {
		if existing.Type == mark.Type && existing.Value == mark.Value {
			return marks
		}
	}
	return append(append([]Mark(nil), marks...), mark)
}

func cloneMarks(marks []Mark) []Mark {
	if len(marks) == 0 {
		return nil
	}
	return append([]Mark(nil), marks...)
}

func containsBlock(nodes []*DocNode) bool {
	for _, node := range nodes {
		if node.IsBlock() {
			return true
		}
	}
	return false
}

// rawTextOf collects the text under a node without interpreting markup.
func rawTextOf(node *xhtml.Node) string {
	var builder strings.Builder
	var walk func(*xhtml.Node)
	walk = func(current *xhtml.Node) {
		if current.Type == xhtml.TextNode {
			builder.WriteString(current.Data)
			return
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return builder.String()
}

func parentTagIs(node *xhtml.Node, tag string) bool {
	return node.Parent != nil && strings.EqualFold(node.Parent.Data, tag)
}

func attrValue(node *xhtml.Node, key string) string {
	for _, attr := range node.Attr {
		if strings.EqualFold(attr.Key, key) {
			return attr.Val
		}
	}
	return ""
}

// collapseSpaces reduces runs of whitespace to one space, the way HTML rendering does, but
// keeps a single leading or trailing space where there was one.
//
// strings.Fields followed by Join trims both ends, which joins words: a text run "Ein " ahead
// of a bold run became "Ein", and the sentence ran together as "EinfetterSatz.".
func collapseSpaces(value string) string {
	collapsed := strings.Join(strings.Fields(value), " ")
	if collapsed == "" {
		return ""
	}
	if strings.HasPrefix(value, " ") || strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\n") {
		collapsed = " " + collapsed
	}
	if strings.HasSuffix(value, " ") || strings.HasSuffix(value, "\t") || strings.HasSuffix(value, "\n") {
		collapsed = collapsed + " "
	}
	return collapsed
}

// containerTypeOf reports the document-node type an HTML element maps to, for deciding
// whether whitespace inside it is content. Unknown elements are treated as inline, which is
// the safer default: an extra space is a smaller loss than a lost word boundary.
func containerTypeOf(node *xhtml.Node) NodeType {
	if node == nil || node.Type != xhtml.ElementNode {
		return NodeText
	}
	switch strings.ToLower(node.Data) {
	case "body", "html", "ul", "ol", "table", "thead", "tbody", "tfoot", "tr", "li", "blockquote":
		return nodeTypeForContainer(strings.ToLower(node.Data))
	}
	return NodeParagraph
}

func nodeTypeForContainer(tag string) NodeType {
	switch tag {
	case "body", "html":
		return NodeRoot
	case "ul", "ol":
		return NodeList
	case "table", "thead", "tbody", "tfoot":
		return NodeTable
	case "tr":
		return NodeTableRow
	case "li":
		return NodeListItem
	case "blockquote":
		return NodeQuote
	}
	return NodeParagraph
}

func escapeHTML(value string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return replacer.Replace(value)
}

// BuildOutline lists the headings of a tree in document order.
//
// It exists so a caller can navigate a document without parsing its HTML again, and so the
// tree is part of the product rather than a library nothing calls.
func BuildOutline(root *DocNode) []sphere.DocumentOutlineEntry {
	if root == nil {
		return nil
	}
	var outline []sphere.DocumentOutlineEntry
	index := 0
	_ = root.Walk(func(node *DocNode) error {
		if node.Type != NodeHeading {
			return nil
		}
		title := strings.TrimSpace(node.PlainText())
		if title == "" {
			return nil
		}
		outline = append(outline, sphere.DocumentOutlineEntry{
			Level: node.headingLevel(),
			Title: title,
			Index: index,
		})
		index++
		return nil
	})
	return outline
}

// ErrEmptyDocument reports a document with no content, which callers treat as "nothing to
// show" rather than as a failure.
var ErrEmptyDocument = errors.New("document has no content")
