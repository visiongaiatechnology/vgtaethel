// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/markdown.go
// Purpose: SPH-078 — export a document as Markdown, from the tree rather than from the markup.
//
// WHY THIS IS HERE AND NOT IN THE BROWSER
//
// Export used to run in the frontend as a handful of regular expressions over the edited HTML.
// That has two problems. A regex over markup cannot tell a heading from a paragraph that
// happens to contain the same text, and it cannot escape what it does not understand — a
// document containing "1. " at the start of a line or a literal "*" came out as different
// Markdown than it went in. Rendering from the tree means the structure is known, so the
// conversion is a mapping and not a guess.
//
// It also means the export is the same for every caller. The Writer, a future Astraea bridge
// and the agent tool all get one implementation instead of three that drift.

package documents

import (
	"fmt"
	"strings"
)

// RenderMarkdown converts a tree to Markdown.
//
// A tree that fails Validate renders as an error rather than as partial Markdown: a
// half-converted document is worse than a refused one, because the operator cannot tell
// which parts are missing.
func RenderMarkdown(node *DocNode) (string, error) {
	if err := node.Validate(); err != nil {
		return "", err
	}
	var builder strings.Builder
	renderMarkdownBlocks(&builder, node, 0)
	// Collapse the runs of blank lines the block writers leave between themselves, and end
	// with exactly one newline.
	out := strings.TrimRight(builder.String(), "\n")
	out = collapseBlankLines(out)
	if out != "" {
		out += "\n"
	}
	return out, nil
}

// collapseBlankLines reduces three or more consecutive newlines to two, which is one blank
// line. Markdown treats any number as a paragraph break, so keeping them would make the
// export differ from the import for no gain.
func collapseBlankLines(value string) string {
	for strings.Contains(value, "\n\n\n") {
		value = strings.ReplaceAll(value, "\n\n\n", "\n\n")
	}
	return value
}

func renderMarkdownBlocks(builder *strings.Builder, node *DocNode, depth int) {
	for _, child := range node.Children {
		renderMarkdownBlock(builder, child, depth)
	}
}

func renderMarkdownBlock(builder *strings.Builder, node *DocNode, depth int) {
	switch node.Type {
	case NodeParagraph:
		builder.WriteString(renderMarkdownInlines(node.Children))
		builder.WriteString("\n\n")

	case NodeHeading:
		builder.WriteString(strings.Repeat("#", node.headingLevel()))
		builder.WriteString(" ")
		builder.WriteString(renderMarkdownInlines(node.Children))
		builder.WriteString("\n\n")

	case NodeList:
		for _, item := range node.Children {
			renderMarkdownListItem(builder, item, depth, node.ordered())
		}
		builder.WriteString("\n")

	case NodeListItem:
		// Reachable when a list item arrives without its list around it — a nested list walked
		// as blocks does exactly that. Without this case it fell through to the default branch
		// and rendered as bare text: no marker, no indentation, silently not a list item.
		renderMarkdownListItem(builder, node, depth, false)

	case NodeQuote:
		var inner strings.Builder
		renderMarkdownBlocks(&inner, node, depth)
		for _, line := range strings.Split(strings.TrimRight(inner.String(), "\n"), "\n") {
			// An empty line inside a quote needs the marker too, or the quote ends there.
			builder.WriteString(">")
			if line != "" {
				builder.WriteString(" " + line)
			}
			builder.WriteString("\n")
		}
		builder.WriteString("\n")

	case NodeCodeBlock:
		builder.WriteString("```\n")
		builder.WriteString(node.Text)
		builder.WriteString("\n```\n\n")

	case NodeRule:
		builder.WriteString("---\n\n")

	case NodeTable:
		renderMarkdownTable(builder, node)

	case NodeImage:
		builder.WriteString(fmt.Sprintf("![%s](%s)\n\n",
			escapeMarkdownText(node.Attrs["alt"]), node.Attrs["src"]))

	default:
		// Any block this renderer does not know is rendered as its text rather than dropped.
		// Losing structure is recoverable; losing the operator's words is not.
		if text := strings.TrimSpace(node.PlainText()); text != "" {
			builder.WriteString(text)
			builder.WriteString("\n\n")
		}
	}
}

func renderMarkdownListItem(builder *strings.Builder, item *DocNode, depth int, ordered bool) {
	indent := strings.Repeat("  ", depth)
	marker := "- "
	if ordered {
		marker = "1. "
	}

	// A list item holds blocks. The first is written on the marker line, the rest are
	// indented under it so they stay part of the item.
	first := true
	for _, child := range item.Children {
		switch child.Type {
		case NodeParagraph:
			text := renderMarkdownInlines(child.Children)
			if first {
				builder.WriteString(indent + marker + text + "\n")
				first = false
				continue
			}
			builder.WriteString(indent + "  " + text + "\n")
		case NodeList:
			if first {
				builder.WriteString(indent + marker + "\n")
				first = false
			}
			renderMarkdownBlocks(builder, child, depth+1)
		default:
			var inner strings.Builder
			renderMarkdownBlock(&inner, child, depth+1)
			text := strings.TrimRight(inner.String(), "\n")
			if first {
				builder.WriteString(indent + marker + text + "\n")
				first = false
				continue
			}
			for _, line := range strings.Split(text, "\n") {
				builder.WriteString(indent + "  " + line + "\n")
			}
		}
	}
	if first {
		// An item with no renderable content still needs its marker, or the list changes
		// length on export.
		builder.WriteString(indent + marker + "\n")
	}
}

func renderMarkdownTable(builder *strings.Builder, table *DocNode) {
	if len(table.Children) == 0 {
		return
	}

	// A pipe table needs a header row. A document whose first row is ordinary cells gets a
	// blank header rather than losing its first row of data to the header position.
	first := table.Children[0]
	headerIsReal := false
	for _, cell := range first.Children {
		if cell.Attrs["header"] == "true" {
			headerIsReal = true
			break
		}
	}

	writeRow := func(row *DocNode) {
		builder.WriteString("|")
		for _, cell := range row.Children {
			builder.WriteString(" ")
			// A pipe inside a cell would end the cell. Escaping is what keeps a table from
			// silently gaining columns.
			builder.WriteString(strings.ReplaceAll(renderMarkdownInlines(cell.Children), "|", `\|`))
			builder.WriteString(" |")
		}
		builder.WriteString("\n")
	}

	if headerIsReal {
		writeRow(first)
	} else {
		builder.WriteString("|")
		for range first.Children {
			builder.WriteString("  |")
		}
		builder.WriteString("\n")
	}

	builder.WriteString("|")
	for range first.Children {
		builder.WriteString(" --- |")
	}
	builder.WriteString("\n")

	rows := table.Children
	if headerIsReal {
		rows = rows[1:]
	}
	for _, row := range rows {
		writeRow(row)
	}
	builder.WriteString("\n")
}

func renderMarkdownInlines(nodes []*DocNode) string {
	var builder strings.Builder
	for _, node := range nodes {
		if node.Type == NodeImage {
			builder.WriteString(fmt.Sprintf("![%s](%s)", escapeMarkdownText(node.Attrs["alt"]), node.Attrs["src"]))
			continue
		}
		if node.Type == NodeRule {
			builder.WriteString("---")
			continue
		}
		if node.Type != NodeText {
			// A block inside inline content is flattened to its text rather than dropped.
			builder.WriteString(renderMarkdownInlines(node.Children))
			continue
		}
		builder.WriteString(markedText(node))
	}
	return builder.String()
}

// markedText applies the inline marks to one run of text.
func markedText(node *DocNode) string {
	text := escapeMarkdownText(node.Text)

	// Newlines inside inline content are hard breaks in HTML. Two trailing spaces is the
	// Markdown spelling of the same thing.
	text = strings.ReplaceAll(text, "\n", "  \n")

	for _, mark := range sortedMarks(node.Marks) {
		switch mark.Type {
		case MarkCode:
			// Inside a code span, Markdown does not interpret anything else, so the escape
			// characters must come back out or they show up in the reader.
			text = "`" + strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(
				strings.ReplaceAll(node.Text, "\\", "\\\\"), "`", "\\`"), "\n", " "), "*", "*") + "`"
		case MarkBold:
			text = "**" + text + "**"
		case MarkItalic:
			text = "*" + text + "*"
		case MarkStrike:
			text = "~~" + text + "~~"
		case MarkUnderline:
			// Markdown has no underline. Keeping the HTML tag is honest: dropping it would
			// lose formatting the operator applied, and inventing a substitute would change
			// the meaning.
			text = "<u>" + text + "</u>"
		case MarkLink:
			text = "[" + text + "](" + mark.Value + ")"
		}
	}
	return text
}

// escapeMarkdownText protects the characters Markdown interprets.
//
// Without it a document containing "1. " at the start of a line becomes a list on export, and
// a paragraph containing "*" becomes emphasis. The export has to round-trip.
func escapeMarkdownText(value string) string {
	replacer := strings.NewReplacer(
		"\\", "\\\\",
		"`", "\\`",
		"*", "\\*",
		"_", "\\_",
		"[", "\\[",
		"]", "\\]",
		"<", "\\<",
		">", "\\>",
		"#", "\\#",
	)
	escaped := replacer.Replace(value)

	// A line that begins with a digit followed by a dot, or with a dash or plus, would be
	// read as a list item.
	lines := strings.Split(escaped, "\n")
	for index, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "+ ") {
			lines[index] = strings.Replace(line, trimmed, "\\"+trimmed, 1)
			continue
		}
		if dot := strings.Index(trimmed, ". "); dot > 0 {
			if isAllDigits(trimmed[:dot]) {
				lines[index] = strings.Replace(line, trimmed, strings.Replace(trimmed, ". ", "\\. ", 1), 1)
			}
		}
	}
	return strings.Join(lines, "\n")
}

func isAllDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// MarkdownMimeType is the content type the export endpoint answers with.
const MarkdownMimeType = "text/markdown; charset=utf-8"
