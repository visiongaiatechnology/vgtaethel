// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/ast_test.go
//
// SPH-064 — the document tree has to be lossless enough to be the basis for everything that
// needs to name a position: track changes, comments, citations, export, version comparison.
//
// The property that matters most is the round trip. If parsing and rendering do not return
// the same tree, then any operation that goes through the tree and back will drift, and the
// Writer will rewrite the operator's document differently every time it is opened.

package documents

import (
	"reflect"
	"strings"
	"testing"
)

func parse(t *testing.T, html string) *DocNode {
	t.Helper()
	doc, err := ParseDocument(html)
	if err != nil {
		t.Fatalf("parse %q: %v", html, err)
	}
	return doc
}

// roundTrip parses, renders and parses again, and reports the second tree.
func roundTrip(t *testing.T, html string) (*DocNode, string) {
	t.Helper()
	first := parse(t, html)
	if err := first.Validate(); err != nil {
		t.Fatalf("the parsed tree is not valid: %v", err)
	}
	rendered, err := Render(first)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return parse(t, rendered), rendered
}

// TestRoundTripIsStable is the core property. Rendering a parsed document and parsing it
// again must produce the same tree, or every open/save cycle rewrites the document.
func TestRoundTripIsStable(t *testing.T) {
	documents := []struct {
		name string
		html string
	}{
		{"paragraph", `<p>Ein Absatz.</p>`},
		{"two paragraphs", `<p>Eins.</p><p>Zwei.</p>`},
		{"heading levels", `<h1>Eins</h1><h2>Zwei</h2><h3>Drei</h3>`},
		{"inline marks", `<p><strong>fett</strong> und <em>kursiv</em> und <u>unterstrichen</u></p>`},
		{"nested marks", `<p><strong>fett mit <em>kursiv</em> darin</strong></p>`},
		{"unordered list", `<ul><li>Eins</li><li>Zwei</li></ul>`},
		{"ordered list", `<ol><li>Erstens</li><li>Zweitens</li></ol>`},
		{"quote", `<blockquote><p>Zitat.</p></blockquote>`},
		{"code block", `<pre><code>x := 1
y := 2</code></pre>`},
		{"inline code", `<p>Nutze <code>fmt.Println</code>.</p>`},
		{"rule", `<p>Oben.</p><hr><p>Unten.</p>`},
		{"link", `<p>Siehe <a href="https://example.com/a?b=1">Beispiel</a>.</p>`},
		{"image", `<p><img src="https://example.com/b.png" alt="Bild"></p>`},
		{"table", `<table><tr><th>Kopf</th><td>Wert</td></tr></table>`},
		{"table with thead", `<table><thead><tr><th>A</th></tr></thead><tbody><tr><td>1</td></tr></tbody></table>`},
		{"mixed document", `<h1>Titel</h1><p>Text mit <strong>Markierung</strong>.</p><ul><li>Punkt</li></ul><hr><p>Ende.</p>`},
	}

	for _, tc := range documents {
		t.Run(tc.name, func(t *testing.T) {
			second, rendered := roundTrip(t, tc.html)
			third, renderedAgain := roundTrip(t, rendered)

			if !reflect.DeepEqual(second, third) {
				t.Errorf("the tree is not stable across a round trip\n first render: %s\nsecond render: %s", rendered, renderedAgain)
			}
		})
	}
}

// TestParagraphsAndHeadingsSurvive covers the shapes the Writer produces every day.
func TestParagraphsAndHeadingsSurvive(t *testing.T) {
	doc := parse(t, `<h1>Titel</h1><p>Absatz.</p>`)

	if len(doc.Children) != 2 {
		t.Fatalf("expected 2 blocks, got %d", len(doc.Children))
	}
	if doc.Children[0].Type != NodeHeading || doc.Children[0].headingLevel() != 1 {
		t.Errorf("first block is %s level %d, want heading level 1", doc.Children[0].Type, doc.Children[0].headingLevel())
	}
	if doc.Children[1].Type != NodeParagraph {
		t.Errorf("second block is %s, want paragraph", doc.Children[1].Type)
	}
	if got := doc.Children[1].PlainText(); got != "Absatz." {
		t.Errorf("paragraph text is %q", got)
	}
}

// TestInlineMarksArePropertiesOfText covers the modelling choice: bold is a property of a
// run of text, not a container, so overlapping marks are representable.
func TestInlineMarksArePropertiesOfText(t *testing.T) {
	doc := parse(t, `<p><strong>fett</strong> normal <em>kursiv</em></p>`)
	paragraph := doc.Children[0]

	if len(paragraph.Children) != 3 {
		t.Fatalf("expected 3 text runs, got %d", len(paragraph.Children))
	}
	if !hasMark(paragraph.Children[0], MarkBold) {
		t.Error("the first run is not bold")
	}
	if len(paragraph.Children[1].Marks) != 0 {
		t.Errorf("the middle run carries marks it should not: %v", paragraph.Children[1].Marks)
	}
	if !hasMark(paragraph.Children[2], MarkItalic) {
		t.Error("the third run is not italic")
	}
}

// TestOverlappingMarksAreRepresentable is what a container model cannot do: text that is
// both bold and italic without one nesting inside the other.
func TestOverlappingMarksAreRepresentable(t *testing.T) {
	doc := parse(t, `<p><strong>fett <em>und kursiv</em></strong></p>`)
	runs := doc.Children[0].Children

	var both *DocNode
	for _, run := range runs {
		if hasMark(run, MarkBold) && hasMark(run, MarkItalic) {
			both = run
		}
	}
	if both == nil {
		t.Fatal("no run carries both marks")
	}
	if both.Text != "und kursiv" {
		t.Errorf("the doubly marked run is %q", both.Text)
	}
}

// TestLinkKeepsItsTarget covers the mark that carries a value.
func TestLinkKeepsItsTarget(t *testing.T) {
	doc := parse(t, `<p>Siehe <a href="https://example.com/a?b=1&amp;c=2">Beispiel</a>.</p>`)

	var link *DocNode
	_ = doc.Walk(func(node *DocNode) error {
		if hasMark(node, MarkLink) {
			link = node
		}
		return nil
	})
	if link == nil {
		t.Fatal("no link mark was produced")
	}
	if link.Text != "Beispiel" {
		t.Errorf("link text is %q", link.Text)
	}
	value := markValue(link, MarkLink)
	if value != "https://example.com/a?b=1&c=2" {
		t.Errorf("link target is %q", value)
	}
}

// TestScriptAndStyleAreDropped covers untrusted input. A document that arrives with a script
// tag must not carry it into the tree, where it would be rendered back out.
func TestScriptAndStyleAreDropped(t *testing.T) {
	doc := parse(t, `<p>Vorher.</p><script>window.__pwned=1;</script><style>p{color:red}</style><p>Nachher.</p>`)

	rendered, err := Render(doc)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(rendered, "script") || strings.Contains(rendered, "__pwned") {
		t.Errorf("a script survived into the tree: %s", rendered)
	}
	if !strings.Contains(rendered, "Vorher.") || !strings.Contains(rendered, "Nachher.") {
		t.Errorf("content around the dropped tags was lost: %s", rendered)
	}
}

// TestUnknownTagsKeepTheirText covers tolerance. A document written by an older version or
// pasted from elsewhere must not lose content because a tag is unfamiliar.
func TestUnknownTagsKeepTheirText(t *testing.T) {
	doc := parse(t, `<p>Text mit <mark>Markierung</mark> und <custom-tag>Inhalt</custom-tag>.</p>`)

	text := doc.Children[0].PlainText()
	if !strings.Contains(text, "Markierung") {
		t.Errorf("text inside an unknown tag was lost: %q", text)
	}
	if !strings.Contains(text, "Inhalt") {
		t.Errorf("text inside a custom tag was lost: %q", text)
	}
}

// TestValidateRefusesImpossibleTrees covers the structural rules. A tree that cannot be
// rendered honestly must be refused rather than rendered as something else.
func TestValidateRefusesImpossibleTrees(t *testing.T) {
	cases := []struct {
		name string
		tree *DocNode
	}{
		{
			name: "table row outside a table",
			tree: &DocNode{Type: NodeRoot, Children: []*DocNode{{Type: NodeTableRow}}},
		},
		{
			name: "block inside a paragraph",
			tree: &DocNode{Type: NodeRoot, Children: []*DocNode{
				{Type: NodeParagraph, Children: []*DocNode{{Type: NodeList}}},
			}},
		},
		{
			name: "text node with children",
			tree: &DocNode{Type: NodeRoot, Children: []*DocNode{
				{Type: NodeText, Text: "x", Children: []*DocNode{{Type: NodeText, Text: "y"}}},
			}},
		},
		{
			name: "list item outside a list",
			tree: &DocNode{Type: NodeRoot, Children: []*DocNode{{Type: NodeListItem}}},
		},
		{
			name: "node without a type",
			tree: &DocNode{Type: NodeRoot, Children: []*DocNode{{}}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.tree.Validate(); err == nil {
				t.Error("an impossible tree was accepted")
			}
			if _, err := Render(tc.tree); err == nil {
				t.Error("an impossible tree was rendered")
			}
		})
	}
}

// TestValidTreePassesValidation is the counterpart, so the rules above are not simply
// refusing everything.
func TestValidTreePassesValidation(t *testing.T) {
	doc := parse(t, `<h1>T</h1><p>Text</p><ul><li>A</li></ul><table><tr><td>1</td></tr></table><hr>`)
	if err := doc.Validate(); err != nil {
		t.Fatalf("a valid tree was refused: %v", err)
	}
}

// TestPlainTextIgnoresMarkup covers the reader's view: the words, not the tags.
func TestPlainTextIgnoresMarkup(t *testing.T) {
	doc := parse(t, `<h1>Titel</h1><p>Ein <strong>fetter</strong> Satz.</p>`)

	text := doc.PlainText()
	if !strings.Contains(text, "Titel") || !strings.Contains(text, "Ein fetter Satz.") {
		t.Errorf("plain text is %q", text)
	}
	if strings.Contains(text, "<") {
		t.Errorf("plain text contains markup: %q", text)
	}
}

// TestSpecialCharactersSurviveEncoding covers content that must not be mangled by a save.
func TestSpecialCharactersSurviveEncoding(t *testing.T) {
	original := `<p>Kaufmännisches &amp; spitze &lt;Klammern&gt; und "Zitate".</p>`
	doc := parse(t, original)

	text := doc.Children[0].PlainText()
	if !strings.Contains(text, "&") || !strings.Contains(text, "<Klammern>") || !strings.Contains(text, `"Zitate"`) {
		t.Errorf("characters were mangled: %q", text)
	}

	_, rendered := roundTrip(t, original)
	if !strings.Contains(rendered, "&amp;") {
		t.Errorf("the ampersand was not escaped on render: %s", rendered)
	}
	if strings.Contains(rendered, "<Klammern>") {
		t.Errorf("angle brackets were not escaped on render: %s", rendered)
	}
}

// TestWhitespaceBetweenBlocksIsNotContent covers markup indentation. A formatted document and
// a minified one must produce the same tree, or saving reformats the operator's file.
func TestWhitespaceBetweenBlocksIsNotContent(t *testing.T) {
	tight := parse(t, `<p>Eins.</p><p>Zwei.</p>`)
	indented := parse(t, "<p>Eins.</p>\n    <p>Zwei.</p>\n")

	if !reflect.DeepEqual(tight, indented) {
		t.Error("indentation between blocks became content")
	}
}

// TestDivWrappingBlocksIsNotAParagraph covers a shape the editor produces: a div used as a
// container. Wrapping it in a paragraph would put a block inside a paragraph, which Validate
// refuses.
func TestDivWrappingBlocksIsNotAParagraph(t *testing.T) {
	doc := parse(t, `<div><p>Eins.</p><p>Zwei.</p></div>`)

	if len(doc.Children) != 2 {
		t.Fatalf("expected the div to be unwrapped into 2 blocks, got %d", len(doc.Children))
	}
	for _, child := range doc.Children {
		if child.Type != NodeParagraph {
			t.Errorf("block is %s, want paragraph", child.Type)
		}
	}
	if err := doc.Validate(); err != nil {
		t.Errorf("the resulting tree is invalid: %v", err)
	}
}

// TestCodeBlockKeepsItsWhitespace covers the one place whitespace is content.
func TestCodeBlockKeepsItsWhitespace(t *testing.T) {
	doc := parse(t, "<pre><code>func main() {\n\tprintln(1)\n}</code></pre>")

	var block *DocNode
	_ = doc.Walk(func(node *DocNode) error {
		if node.Type == NodeCodeBlock {
			block = node
		}
		return nil
	})
	if block == nil {
		t.Fatal("no code block was produced")
	}
	if !strings.Contains(block.Text, "\t") {
		t.Errorf("indentation inside the code block was collapsed: %q", block.Text)
	}
	if !strings.Contains(block.Text, "\n") {
		t.Errorf("line breaks inside the code block were lost: %q", block.Text)
	}
}

// TestTableStructureSurvives covers thead/tbody, which hold rows but are not tables.
func TestTableStructureSurvives(t *testing.T) {
	doc := parse(t, `<table><thead><tr><th>Kopf</th></tr></thead><tbody><tr><td>Wert</td></tr></tbody></table>`)

	var table *DocNode
	_ = doc.Walk(func(node *DocNode) error {
		if node.Type == NodeTable {
			table = node
		}
		return nil
	})
	if table == nil {
		t.Fatal("no table was produced")
	}
	if len(table.Children) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(table.Children))
	}
	if table.Children[0].Children[0].Attrs["header"] != "true" {
		t.Error("the header cell lost its header attribute")
	}
}

// TestWalkVisitsEveryNode covers the traversal that later operations depend on.
func TestWalkVisitsEveryNode(t *testing.T) {
	doc := parse(t, `<h1>T</h1><ul><li>A</li><li>B</li></ul>`)

	count := 0
	if err := doc.Walk(func(*DocNode) error { count++; return nil }); err != nil {
		t.Fatalf("walk: %v", err)
	}
	// root + heading + text + list + 2 items + 2 texts
	if count != 8 {
		t.Errorf("walk visited %d nodes, want 8", count)
	}
}

// TestEmptyDocumentProducesAnEmptyTree covers the fresh-document case.
func TestEmptyDocumentProducesAnEmptyTree(t *testing.T) {
	doc := parse(t, "")

	if len(doc.Children) != 0 {
		t.Errorf("an empty document produced %d nodes", len(doc.Children))
	}
	if err := doc.Validate(); err != nil {
		t.Errorf("an empty tree is invalid: %v", err)
	}
}

func hasMark(node *DocNode, mark MarkType) bool {
	for _, existing := range node.Marks {
		if existing.Type == mark {
			return true
		}
	}
	return false
}

func markValue(node *DocNode, mark MarkType) string {
	for _, existing := range node.Marks {
		if existing.Type == mark {
			return existing.Value
		}
	}
	return ""
}

// TestBuildOutlineFollowsTheHeadingStructure covers the deriving step that makes the tree
// reachable from the product. Order, level and text all come from the tree, not from a
// regular expression over the markup.
func TestBuildOutlineFollowsTheHeadingStructure(t *testing.T) {
	doc := parse(t, `<h1>Titel</h1><p>Text.</p><h2>Abschnitt A</h2><p>Mehr.</p><h3>Unterabschnitt</h3><h2>Abschnitt B</h2>`)

	outline := BuildOutline(doc)
	if len(outline) != 4 {
		t.Fatalf("expected 4 headings, got %d: %+v", len(outline), outline)
	}

	want := []struct {
		level int
		title string
	}{
		{1, "Titel"},
		{2, "Abschnitt A"},
		{3, "Unterabschnitt"},
		{2, "Abschnitt B"},
	}
	for index, expected := range want {
		if outline[index].Level != expected.level {
			t.Errorf("heading %d has level %d, want %d", index, outline[index].Level, expected.level)
		}
		if outline[index].Title != expected.title {
			t.Errorf("heading %d is %q, want %q", index, outline[index].Title, expected.title)
		}
		if outline[index].Index != index {
			t.Errorf("heading %d has index %d", index, outline[index].Index)
		}
	}
}

// TestBuildOutlineIgnoresMarkupInsideHeadings covers a heading with inline formatting: the
// outline carries the words, not the tags.
func TestBuildOutlineIgnoresMarkupInsideHeadings(t *testing.T) {
	doc := parse(t, `<h2>Ein <strong>wichtiger</strong> Titel</h2>`)

	outline := BuildOutline(doc)
	if len(outline) != 1 {
		t.Fatalf("expected 1 heading, got %d", len(outline))
	}
	if outline[0].Title != "Ein wichtiger Titel" {
		t.Errorf("outline title is %q", outline[0].Title)
	}
}

// TestBuildOutlineOnADocumentWithoutHeadings covers the ordinary case of prose with no
// structure, which must produce nothing rather than an entry with an empty title.
func TestBuildOutlineOnADocumentWithoutHeadings(t *testing.T) {
	doc := parse(t, `<p>Nur Fliesstext.</p><p>Und noch ein Absatz.</p>`)

	if outline := BuildOutline(doc); len(outline) != 0 {
		t.Errorf("a document without headings produced %d entries", len(outline))
	}
}
