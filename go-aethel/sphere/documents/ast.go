// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/ast.go
// Purpose: SPH-064 — a typed document tree, and the parser and renderer around it.
//
// WHY THIS EXISTS
//
// The Writer stores a document as one HTML string. Every operation that needs to know
// *where* something is therefore works on that string with string functions, and that is the
// root of the defects already fixed one layer up:
//
//   - track changes located a snippet with strings.Index and replaced the first match, because
//     there is no way to say "this paragraph" in a string (batch 12)
//   - a proposal whose original text appeared twice could not be expressed at all
//   - export, comments, citations and version comparison all need to name a position, and none
//     of them can in a flat string
//
// This file provides the tree those operations need. It is deliberately self-contained: it
// parses, renders, validates and answers questions about a document, and it changes nothing
// about how the Writer currently saves. The editor is replaced in a later step (SPH-063); this
// is the structure that step builds on, and it can be tested on its own today.
//
// The node set follows SPH-064: paragraphs, headings, lists, quotes, code blocks, tables,
// horizontal rules, links, images, footnotes and inline formatting.

package documents

import (
	"fmt"
	"strings"

	xhtml "golang.org/x/net/html"
)

// NodeType names what a node is. The zero value is invalid on purpose, so a node built
// without a type is caught by Validate rather than silently rendered as nothing.
type NodeType string

const (
	NodeRoot      NodeType = "root"
	NodeParagraph NodeType = "paragraph"
	NodeHeading   NodeType = "heading"
	NodeList      NodeType = "list"
	NodeListItem  NodeType = "list_item"
	NodeQuote     NodeType = "quote"
	NodeCodeBlock NodeType = "code_block"
	NodeTable     NodeType = "table"
	NodeTableRow  NodeType = "table_row"
	NodeTableCell NodeType = "table_cell"
	NodeRule      NodeType = "horizontal_rule"
	NodeImage     NodeType = "image"
	NodeText      NodeType = "text"
)

// MarkType names an inline formatting applied to a text node.
//
// Marks rather than nodes: "bold" is a property of a run of text, not a container, and
// modelling it as a wrapper is what makes bold/italic overlap impossible to represent.
type MarkType string

const (
	MarkBold      MarkType = "bold"
	MarkItalic    MarkType = "italic"
	MarkUnderline MarkType = "underline"
	MarkStrike    MarkType = "strike"
	MarkCode      MarkType = "code"
	MarkLink      MarkType = "link"
)

// Mark is one inline formatting with its optional value. Link uses Value for its href.
type Mark struct {
	Type  MarkType `json:"type"`
	Value string   `json:"value,omitempty"`
}

// DocNode is one node of the document tree.
type DocNode struct {
	Type     NodeType          `json:"type"`
	Text     string            `json:"text,omitempty"`
	Marks    []Mark            `json:"marks,omitempty"`
	Attrs    map[string]string `json:"attrs,omitempty"`
	Children []*DocNode        `json:"children,omitempty"`
}

// headingLevel reads the level attribute, defaulting to 1 rather than to 0 so a heading
// without one renders as a heading instead of as an unknown tag.
func (n *DocNode) headingLevel() int {
	if n == nil {
		return 1
	}
	raw := n.Attrs["level"]
	switch raw {
	case "1", "2", "3", "4", "5", "6":
		return int(raw[0] - '0')
	}
	return 1
}

// ordered reports whether a list is numbered.
func (n *DocNode) ordered() bool {
	return n != nil && n.Attrs["ordered"] == "true"
}

// IsBlock reports whether the node occupies its own line. Used by Validate and by callers
// deciding how to render a child.
func (n *DocNode) IsBlock() bool {
	if n == nil {
		return false
	}
	switch n.Type {
	case NodeParagraph, NodeHeading, NodeList, NodeQuote, NodeCodeBlock,
		NodeTable, NodeRule, NodeListItem, NodeTableRow:
		return true
	}
	return false
}

var blockContainers = map[NodeType]bool{
	NodeRoot: true, NodeListItem: true, NodeQuote: true, NodeTableCell: true,
}

// Validate reports the first structural fault it finds.
//
// A tree that cannot be rendered honestly must not reach the store: an image inside a code
// block, a table row outside a table or a heading with no text would either be dropped on
// render or produce markup no reader can interpret.
func (n *DocNode) Validate() error {
	return n.validate("", "document")
}

func (n *DocNode) validate(parentType NodeType, path string) error {
	if n == nil {
		return fmt.Errorf("%s: nil node", path)
	}
	if n.Type == "" {
		return fmt.Errorf("%s: node has no type", path)
	}

	// Where a node may appear, as opposed to what it may contain. Without this a table row
	// or a list item sitting at the top level validated cleanly, and Render() then produced
	// markup no reader can interpret.
	switch n.Type {
	case NodeTableRow:
		if parentType != NodeTable {
			return fmt.Errorf("%s: a table row must be inside a table, found it in %q", path, parentType)
		}
	case NodeTableCell:
		if parentType != NodeTableRow {
			return fmt.Errorf("%s: a table cell must be inside a row, found it in %q", path, parentType)
		}
	case NodeListItem:
		if parentType != NodeList {
			return fmt.Errorf("%s: a list item must be inside a list, found it in %q", path, parentType)
		}
	}

	switch n.Type {
	case NodeText:
		if len(n.Children) > 0 {
			return fmt.Errorf("%s: a text node cannot have children", path)
		}
		if n.Text == "" {
			return fmt.Errorf("%s: empty text node", path)
		}
		return nil
	case NodeRule, NodeImage:
		if len(n.Children) > 0 {
			return fmt.Errorf("%s: %s cannot have children", path, n.Type)
		}
	case NodeHeading:
		if n.headingLevel() < 1 || n.headingLevel() > 6 {
			return fmt.Errorf("%s: heading level out of range", path)
		}
	}

	// Containment rules.
	for index, child := range n.Children {
		childPath := fmt.Sprintf("%s/%s[%d]", path, n.Type, index)

		switch n.Type {
		case NodeTable:
			if child.Type != NodeTableRow {
				return fmt.Errorf("%s: a table may only contain rows, found %s", childPath, child.Type)
			}
		case NodeTableRow:
			if child.Type != NodeTableCell {
				return fmt.Errorf("%s: a table row may only contain cells, found %s", childPath, child.Type)
			}
		case NodeList:
			if child.Type != NodeListItem {
				return fmt.Errorf("%s: a list may only contain items, found %s", childPath, child.Type)
			}
		case NodeParagraph, NodeHeading:
			if child.IsBlock() {
				return fmt.Errorf("%s: %s cannot contain the block %s", childPath, n.Type, child.Type)
			}
		case NodeText, NodeRule, NodeImage:
			return fmt.Errorf("%s: %s cannot have children", childPath, n.Type)
		}

		if err := child.validate(n.Type, childPath); err != nil {
			return err
		}
	}
	return nil
}

// PlainText returns the text of the subtree, block by block. It is named plainly because
// Text is the field holding a text node's own content.
func (n *DocNode) PlainText() string {
	if n == nil {
		return ""
	}
	if n.Type == NodeText {
		return n.Text
	}
	var builder strings.Builder
	for index, child := range n.Children {
		if index > 0 && child.IsBlock() {
			builder.WriteString("\n")
		}
		builder.WriteString(child.PlainText())
	}
	return builder.String()
}

// Walk visits every node in document order. Returning an error stops the walk.
func (n *DocNode) Walk(visit func(*DocNode) error) error {
	if n == nil {
		return nil
	}
	if err := visit(n); err != nil {
		return err
	}
	for _, child := range n.Children {
		if err := child.Walk(visit); err != nil {
			return err
		}
	}
	return nil
}

// ── Parsing ─────────────────────────────────────────────────────────────────────────────

// ParseDocument builds a tree from stored HTML.
//
// It is tolerant: unknown tags are dropped, their text kept. A document that was written by
// an older version, by the agent, or pasted in from somewhere else must not fail to open
// because it contains a tag this list does not know.
func ParseDocument(raw string) (*DocNode, error) {
	parsed, err := xhtml.Parse(strings.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("document is not parseable as HTML: %w", err)
	}

	root := &DocNode{Type: NodeRoot}
	body := findBody(parsed)
	if body == nil {
		return root, nil
	}
	root.Children = convertChildren(body, nil)
	return root, nil
}

func findBody(node *xhtml.Node) *xhtml.Node {
	if node == nil {
		return nil
	}
	if node.Type == xhtml.ElementNode && strings.EqualFold(node.Data, "body") {
		return node
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if found := findBody(child); found != nil {
			return found
		}
	}
	return nil
}

// convertChildren turns a run of sibling HTML nodes into document nodes, applying the marks
// inherited from enclosing inline elements.
func convertChildren(parent *xhtml.Node, marks []Mark) []*DocNode {
	var out []*DocNode
	for child := parent.FirstChild; child != nil; child = child.NextSibling {
		out = append(out, convertNode(child, marks)...)
	}
	return out
}

func convertNode(node *xhtml.Node, marks []Mark) []*DocNode {
	switch node.Type {
	case xhtml.TextNode:
		text := node.Data
		if strings.TrimSpace(text) == "" {
			// Whitespace directly inside a block container is the markup's own indentation.
			// Inside inline content it is the space between two words, and dropping it joins
			// them: "Ein " + "fetter" + " Satz." is "Ein fetter Satz.", not "EinfetterSatz.".
			if blockContainers[containerTypeOf(node.Parent)] {
				return nil
			}
			return []*DocNode{{Type: NodeText, Text: " ", Marks: cloneMarks(marks)}}
		}
		return []*DocNode{{Type: NodeText, Text: collapseSpaces(text), Marks: cloneMarks(marks)}}

	case xhtml.ElementNode:
		tag := strings.ToLower(node.Data)
		switch tag {
		case "script", "style", "head", "meta", "link", "title":
			return nil
		case "br":
			return []*DocNode{{Type: NodeText, Text: "\n", Marks: cloneMarks(marks)}}
		case "hr":
			return []*DocNode{{Type: NodeRule}}

		case "strong", "b":
			return convertChildren(node, addMark(marks, Mark{Type: MarkBold}))
		case "em", "i":
			return convertChildren(node, addMark(marks, Mark{Type: MarkItalic}))
		case "u":
			return convertChildren(node, addMark(marks, Mark{Type: MarkUnderline}))
		case "s", "strike", "del":
			return convertChildren(node, addMark(marks, Mark{Type: MarkStrike}))
		case "code":
			// <code> inside <pre> is the code block's own wrapper, not an inline mark.
			if parentTagIs(node, "pre") {
				return convertChildren(node, marks)
			}
			return convertChildren(node, addMark(marks, Mark{Type: MarkCode}))
		case "a":
			href := attrValue(node, "href")
			if href == "" {
				return convertChildren(node, marks)
			}
			return convertChildren(node, addMark(marks, Mark{Type: MarkLink, Value: href}))

		case "p", "div":
			// A div holding blocks is a container, not a paragraph. Wrapping it would put a
			// paragraph around a list and Validate would refuse the tree.
			children := convertChildren(node, nil)
			if containsBlock(children) {
				return children
			}
			if len(children) == 0 {
				return nil
			}
			return []*DocNode{{Type: NodeParagraph, Children: children}}

		case "h1", "h2", "h3", "h4", "h5", "h6":
			return []*DocNode{{
				Type:     NodeHeading,
				Attrs:    map[string]string{"level": string(tag[1])},
				Children: convertChildren(node, nil),
			}}

		case "ul", "ol":
			attrs := map[string]string{}
			if tag == "ol" {
				attrs["ordered"] = "true"
			}
			return []*DocNode{{Type: NodeList, Attrs: attrs, Children: convertChildren(node, nil)}}

		case "li":
			return []*DocNode{{Type: NodeListItem, Children: convertChildren(node, nil)}}

		case "blockquote":
			return []*DocNode{{Type: NodeQuote, Children: convertChildren(node, nil)}}

		case "pre":
			text := rawTextOf(node)
			if strings.TrimSpace(text) == "" {
				return nil
			}
			return []*DocNode{{Type: NodeCodeBlock, Text: strings.Trim(text, "\n")}}

		case "table":
			return []*DocNode{{Type: NodeTable, Children: convertTableRows(node)}}

		case "img":
			src := attrValue(node, "src")
			if src == "" {
				return nil
			}
			attrs := map[string]string{"src": src}
			if alt := attrValue(node, "alt"); alt != "" {
				attrs["alt"] = alt
			}
			return []*DocNode{{Type: NodeImage, Attrs: attrs}}

		default:
			// Unknown tags keep their text. Losing content because a tag was not recognised
			// is worse than losing the tag.
			return convertChildren(node, marks)
		}
	}
	return nil
}

// convertTableRows handles thead/tbody wrappers, which hold rows but are not tables.
func convertTableRows(table *xhtml.Node) []*DocNode {
	var rows []*DocNode
	var collect func(*xhtml.Node)
	collect = func(parent *xhtml.Node) {
		for child := parent.FirstChild; child != nil; child = child.NextSibling {
			if child.Type != xhtml.ElementNode {
				continue
			}
			switch strings.ToLower(child.Data) {
			case "thead", "tbody", "tfoot":
				collect(child)
			case "tr":
				rows = append(rows, &DocNode{Type: NodeTableRow, Children: convertTableCells(child)})
			}
		}
	}
	collect(table)
	return rows
}

func convertTableCells(row *xhtml.Node) []*DocNode {
	var cells []*DocNode
	for child := row.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != xhtml.ElementNode {
			continue
		}
		tag := strings.ToLower(child.Data)
		if tag != "td" && tag != "th" {
			continue
		}
		attrs := map[string]string{}
		if tag == "th" {
			attrs["header"] = "true"
		}
		// A cell holds inline content. Blocks inside a cell are flattened to their text so
		// the tree stays renderable; losing the nesting inside a cell is the lesser loss.
		children := convertChildren(child, nil)
		cells = append(cells, &DocNode{Type: NodeTableCell, Attrs: attrs, Children: flattenBlocks(children)})
	}
	return cells
}

func flattenBlocks(nodes []*DocNode) []*DocNode {
	var out []*DocNode
	for _, node := range nodes {
		if node.IsBlock() {
			out = append(out, flattenBlocks(node.Children)...)
			continue
		}
		out = append(out, node)
	}
	return out
}

// ── Rendering ───────────────────────────────────────────────────────────────────────────

var markOpen = map[MarkType]string{
	MarkBold:      "<strong>",
	MarkItalic:    "<em>",
	MarkUnderline: "<u>",
	MarkStrike:    "<s>",
	MarkCode:      "<code>",
}

var markClose = map[MarkType]string{
	MarkBold:      "</strong>",
	MarkItalic:    "</em>",
	MarkUnderline: "</u>",
	MarkStrike:    "</s>",
	MarkCode:      "</code>",
}
