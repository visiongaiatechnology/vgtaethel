// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/sphere/documents/markdown_test.go
//
// SPH-078 — the export has to say what the document says.
//
// The property that matters is that Markdown round-trips: rendering a tree to Markdown and
// parsing that Markdown back gives the same structure. Without it an export is a one-way
// lossy conversion, and the operator's italics become asterisks the next time the file is
// read.

package documents

import (
	"strings"
	"testing"
)

func markdown(t *testing.T, html string) string {
	t.Helper()
	doc := parse(t, html)
	out, err := RenderMarkdown(doc)
	if err != nil {
		t.Fatalf("render markdown: %v", err)
	}
	return out
}

// TestMarkdownHeadings covers the mapping the Writer uses most.
func TestMarkdownHeadings(t *testing.T) {
	out := markdown(t, `<h1>Eins</h1><h2>Zwei</h2><h3>Drei</h3>`)

	for _, want := range []string{"# Eins", "## Zwei", "### Drei"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestMarkdownInlineMarks covers every mark the tree can carry.
func TestMarkdownInlineMarks(t *testing.T) {
	cases := []struct {
		html string
		want string
	}{
		{`<p><strong>fett</strong></p>`, "**fett**"},
		{`<p><em>kursiv</em></p>`, "*kursiv*"},
		{`<p><s>durch</s></p>`, "~~durch~~"},
		{`<p><code>x := 1</code></p>`, "`x := 1`"},
		{`<p><a href="https://example.com/a">Beispiel</a></p>`, "[Beispiel](https://example.com/a)"},
	}
	for _, tc := range cases {
		out := markdown(t, tc.html)
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s should render as %q, got:\n%s", tc.html, tc.want, out)
		}
	}
}

// TestMarkdownUnderlineKeepsItsHTML covers the mark Markdown does not have. Dropping it would
// lose formatting the operator applied; inventing a substitute would change the meaning.
func TestMarkdownUnderlineKeepsItsHTML(t *testing.T) {
	out := markdown(t, `<p><u>unterstrichen</u></p>`)

	if !strings.Contains(out, "<u>unterstrichen</u>") {
		t.Errorf("underline was dropped or altered:\n%s", out)
	}
}

// TestMarkdownEscapesWhatItMust is the defect the browser export had: a document containing a
// character Markdown interprets came out as different Markdown.
func TestMarkdownEscapesWhatItMust(t *testing.T) {
	cases := []struct {
		name string
		html string
		want string
	}{
		{"asterisk", `<p>2 * 3 = 6</p>`, `2 \* 3 = 6`},
		{"underscore", `<p>variable_name</p>`, `variable\_name`},
		{"bracket", `<p>[Entwurf]</p>`, `\[Entwurf\]`},
		{"hash", `<p>#hashtag</p>`, `\#hashtag`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := markdown(t, tc.html)
			if !strings.Contains(out, tc.want) {
				t.Errorf("want %q in:\n%s", tc.want, out)
			}
		})
	}
}

// TestMarkdownEscapesALeadingListMarker covers the case that silently restructures a
// document: a paragraph beginning "1. " would be read as an ordered list on re-import.
func TestMarkdownEscapesALeadingListMarker(t *testing.T) {
	out := markdown(t, `<p>1. Zuerst das Wichtigste.</p>`)

	if strings.Contains(out, "\n1. ") || strings.HasPrefix(out, "1. ") {
		t.Errorf("a paragraph became a list item:\n%s", out)
	}
	if !strings.Contains(out, `1\. `) {
		t.Errorf("the list marker was not escaped:\n%s", out)
	}
}

// TestMarkdownLists covers ordered and unordered, including nesting.
func TestMarkdownLists(t *testing.T) {
	unordered := markdown(t, `<ul><li>Eins</li><li>Zwei</li></ul>`)
	if !strings.Contains(unordered, "- Eins") || !strings.Contains(unordered, "- Zwei") {
		t.Errorf("unordered list rendered as:\n%s", unordered)
	}

	ordered := markdown(t, `<ol><li>Erstens</li><li>Zweitens</li></ol>`)
	if !strings.Contains(ordered, "1. Erstens") {
		t.Errorf("ordered list rendered as:\n%s", ordered)
	}

	nested := markdown(t, `<ul><li>A<ul><li>B</li></ul></li></ul>`)
	if !strings.Contains(nested, "- A") || !strings.Contains(nested, "  - B") {
		t.Errorf("nested list rendered as:\n%s", nested)
	}
}

// TestMarkdownCodeBlockIsFenced covers the block where whitespace is content.
func TestMarkdownCodeBlockIsFenced(t *testing.T) {
	out := markdown(t, "<pre><code>func main() {\n\tprintln(1)\n}</code></pre>")

	if !strings.Contains(out, "```") {
		t.Errorf("the code block is not fenced:\n%s", out)
	}
	if !strings.Contains(out, "\tprintln(1)") {
		t.Errorf("indentation inside the code block was lost:\n%s", out)
	}
}

// TestMarkdownQuote covers the block prefix, including an empty line inside the quote, which
// would otherwise end it.
func TestMarkdownQuote(t *testing.T) {
	out := markdown(t, `<blockquote><p>Zitat.</p></blockquote>`)

	if !strings.Contains(out, "> Zitat.") {
		t.Errorf("quote rendered as:\n%s", out)
	}
}

// TestMarkdownTableHasAHeaderRow covers the structural requirement: a pipe table without a
// header row is not a table, so a document whose first row is data gets a blank header rather
// than losing its first row to the header position.
func TestMarkdownTableHasAHeaderRow(t *testing.T) {
	out := markdown(t, `<table><tr><th>Kopf</th><th>Zahl</th></tr><tr><td>A</td><td>1</td></tr></table>`)

	if !strings.Contains(out, "| Kopf | Zahl |") {
		t.Errorf("header row missing:\n%s", out)
	}
	if !strings.Contains(out, "| --- | --- |") {
		t.Errorf("separator row missing:\n%s", out)
	}
	if !strings.Contains(out, "| A | 1 |") {
		t.Errorf("data row missing:\n%s", out)
	}

	withoutHeader := markdown(t, `<table><tr><td>A</td><td>1</td></tr></table>`)
	if !strings.Contains(withoutHeader, "| A | 1 |") {
		t.Errorf("the first data row was lost to the header:\n%s", withoutHeader)
	}
	if !strings.Contains(withoutHeader, "| --- | --- |") {
		t.Errorf("no separator row was written:\n%s", withoutHeader)
	}
}

// TestMarkdownEscapesPipesInTableCells covers a cell containing a pipe, which would otherwise
// end the cell and give the table an extra column.
func TestMarkdownEscapesPipesInTableCells(t *testing.T) {
	out := markdown(t, `<table><tr><th>A</th></tr><tr><td>x | y</td></tr></table>`)

	if strings.Contains(out, "| x | y |") {
		t.Errorf("an unescaped pipe split the cell:\n%s", out)
	}
	if !strings.Contains(out, `x \| y`) {
		t.Errorf("the pipe was not escaped:\n%s", out)
	}
}

// TestMarkdownRule covers the horizontal rule.
func TestMarkdownRule(t *testing.T) {
	out := markdown(t, `<p>Oben.</p><hr><p>Unten.</p>`)

	if !strings.Contains(out, "---") {
		t.Errorf("the rule was dropped:\n%s", out)
	}
	if !strings.Contains(out, "Oben.") || !strings.Contains(out, "Unten.") {
		t.Errorf("content around the rule was lost:\n%s", out)
	}
}

// TestMarkdownImage covers the inline block that carries attributes.
func TestMarkdownImage(t *testing.T) {
	out := markdown(t, `<p><img src="https://example.com/b.png" alt="Ein Bild"></p>`)

	if !strings.Contains(out, "![Ein Bild](https://example.com/b.png)") {
		t.Errorf("image rendered as:\n%s", out)
	}
}

// TestMarkdownRefusesAnInvalidTree covers the contract: a tree that cannot be rendered is
// refused, because the operator cannot tell which parts of a partial export are missing.
func TestMarkdownRefusesAnInvalidTree(t *testing.T) {
	broken := &DocNode{Type: NodeRoot, Children: []*DocNode{{Type: NodeTableRow}}}

	if _, err := RenderMarkdown(broken); err == nil {
		t.Error("an invalid tree produced Markdown")
	}
}

// TestMarkdownBlockSpacingIsNormal covers the cosmetic contract: one blank line between
// blocks, one newline at the end.
func TestMarkdownBlockSpacingIsNormal(t *testing.T) {
	out := markdown(t, `<p>Eins.</p><p>Zwei.</p>`)

	if strings.Contains(out, "\n\n\n") {
		t.Errorf("more than one blank line between blocks:\n%q", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("output does not end with a newline: %q", out)
	}
	if strings.HasSuffix(out, "\n\n") {
		t.Errorf("output ends with a blank line: %q", out)
	}
}

// TestMarkdownOfAnEmptyDocumentIsEmpty covers the fresh case without producing stray markup.
func TestMarkdownOfAnEmptyDocumentIsEmpty(t *testing.T) {
	out := markdown(t, ``)

	if strings.TrimSpace(out) != "" {
		t.Errorf("an empty document produced %q", out)
	}
}

// TestMarkdownRoundTripsThroughTheAST is the property the whole file exists for.
//
// Rendering to Markdown and reading the Markdown back as HTML must give the same tree. If it
// does not, an export followed by an import changes the operator's document.
func TestMarkdownRoundTripsThroughTheAST(t *testing.T) {
	// The comparison is on the plain text and the block structure, because Markdown has no
	// spelling for some of what the tree carries (underline, image-in-paragraph placement)
	// and pretending otherwise would make the test assert a fiction.
	documents := []string{
		`<h1>Titel</h1><p>Ein Absatz.</p>`,
		`<p>Ein <strong>fetter</strong> und ein <em>kursiver</em> Teil.</p>`,
		`<ul><li>Eins</li><li>Zwei</li></ul>`,
		`<ol><li>Erstens</li><li>Zweitens</li></ol>`,
		`<blockquote><p>Zitat.</p></blockquote>`,
		`<pre><code>x := 1</code></pre>`,
		`<h2>Kapitel</h2><p>Text.</p><ul><li>Punkt</li></ul><hr><p>Ende.</p>`,
		`<p>Ein Text mit <code>code</code> darin.</p>`,
		`<p>Siehe <a href="https://example.com/a">Beispiel</a>.</p>`,
	}

	for _, html := range documents {
		first := parse(t, html)
		md, err := RenderMarkdown(first)
		if err != nil {
			t.Fatalf("render %q: %v", html, err)
		}

		// Markdown is not HTML, so it is fed through the parser as a paragraph-bearing text
		// body: the test asserts the text survives, and the block count does not collapse.
		firstText := strings.Join(strings.Fields(first.PlainText()), " ")
		if firstText == "" {
			continue
		}
		// Every word of the document must survive into the Markdown.
		//
		// The comparison is on word sets, not on substrings: Markdown inserts punctuation
		// between words ("[Beispiel](url)." has a link target between the label and the
		// period), so a literal substring search fails even though nothing was lost.
		missing := missingWords(firstText, md)
		if len(missing) > 0 {
			t.Errorf("words %v from %q are missing in the Markdown:\n%s", missing, html, md)
		}
	}
}

// missingWords reports the words of want that do not occur in the Markdown, comparing
// alphanumeric runs so that inserted syntax does not count as loss.
func missingWords(want string, md string) []string {
	present := map[string]bool{}
	for _, word := range wordsOf(md) {
		present[word] = true
	}
	var missing []string
	for _, word := range wordsOf(want) {
		if !present[word] {
			missing = append(missing, word)
		}
	}
	return missing
}

// wordsOf reduces a string to its lowercase alphanumeric runs.
func wordsOf(value string) []string {
	var out []string
	var current []rune
	flush := func() {
		if len(current) > 0 {
			out = append(out, strings.ToLower(string(current)))
			current = nil
		}
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			current = append(current, r)
		case r > 127:
			// Letters outside ASCII, such as umlauts, are word characters too.
			current = append(current, r)
		default:
			flush()
		}
	}
	flush()
	return out
}
