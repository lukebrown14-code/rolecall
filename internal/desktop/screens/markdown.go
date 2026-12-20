package screens

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Rendering Workspace Markdown. A file is not trusted: jd.md is a scraped job ad. So raw
// HTML is shown as text, only http, https and mailto links are links, and no image is
// fetched. Every screen draws Markdown through prose, which also turns htmx off inside it.

const (
	// afterBuiltins orders safeLinks behind goldmark's own transformers.
	afterBuiltins = 1000
	lowestHeading = 6
)

// markdown is goldmark without its two raw HTML parsers, so a tag is read as the text it
// is and escaped like any other.
var markdown = newMarkdown(1)

func newMarkdown(headingOffset int) goldmark.Markdown {
	return goldmark.New(
		goldmark.WithParser(parser.NewParser(
			parser.WithBlockParsers(without(parser.DefaultBlockParsers(), parser.NewHTMLBlockParser())...),
			parser.WithInlineParsers(without(parser.DefaultInlineParsers(), parser.NewRawHTMLParser())...),
			parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
			parser.WithASTTransformers(util.Prioritized(safeLinks{headingOffset}, afterBuiltins)),
		)),
		goldmark.WithExtensions(extension.GFM),
	)
}

func without(all []util.PrioritizedValue, unwanted any) []util.PrioritizedValue {
	var kept []util.PrioritizedValue
	for _, v := range all {
		if v.Value != unwanted {
			kept = append(kept, v)
		}
	}
	return kept
}

// linkSchemes are the only addresses a link in a document may lead to.
var linkSchemes = []string{"http://", "https://", "mailto:"}

// linkable reports that a destination, as it will be written out, is one to follow.
func linkable(destination []byte) bool {
	d := strings.ToLower(string(destination))
	for _, scheme := range linkSchemes {
		if strings.HasPrefix(d, scheme) {
			return true
		}
	}
	return false
}

// safeLinks rewrites a parsed document: an unwanted link keeps only its words, an image
// becomes its description, a link opens apart from this page, and headings go one level
// down, under the record's own.
type safeLinks struct{ headingOffset int }

func (s safeLinks) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	var unwrap, drop []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			n.Level = min(n.Level+s.headingOffset, lowestHeading)
		case *ast.Image:
			unwrap = append(unwrap, n)
		case *ast.Link:
			if linkable(util.URLEscape(n.Destination, true)) {
				external(n)
			} else {
				unwrap = append(unwrap, n)
			}
		case *ast.AutoLink:
			url := util.URLEscape(n.URL(reader.Source()), false)
			if n.AutoLinkType == ast.AutoLinkEmail || linkable(url) {
				external(n)
			} else {
				drop = append(drop, n)
			}
		}
		return ast.WalkContinue, nil
	})
	for _, n := range unwrap {
		parent := n.Parent()
		for child := n.FirstChild(); child != nil; child = n.FirstChild() {
			parent.InsertBefore(parent, n, child)
		}
		parent.RemoveChild(parent, n)
	}
	for _, n := range drop {
		label := ast.NewString(n.(*ast.AutoLink).Label(reader.Source()))
		n.Parent().ReplaceChild(n.Parent(), n, label)
	}
}

func external(n ast.Node) {
	n.SetAttributeString("target", []byte("_blank"))
	n.SetAttributeString("rel", []byte("noopener noreferrer"))
}

// proseHTML renders Markdown, without its wrapper. A wide table scrolls by itself, and a
// table cell's alignment style is dropped: the Content-Security-Policy allows no inline
// style, and app.css already left-aligns a cell.
func proseHTML(source []byte) string {
	var out bytes.Buffer
	if err := markdown.Convert(frontMatterless(source), &out); err != nil {
		return "<p>" + template.HTMLEscapeString(string(source)) + "</p>"
	}
	// Both tags can only be goldmark's own: a "<" from the document is escaped.
	return tableAlign.ReplaceAllString(strings.NewReplacer("<table>", `<div class="table-wrap"><table>`, "</table>", "</table></div>").Replace(out.String()), "")
}

// tableAlign is the alignment style goldmark adds to an aligned table cell. The policy
// allows no inline style, so it is dropped and app.css does the aligning.
var tableAlign = regexp.MustCompile(` style="text-align:(?:left|right|center)"`)

// prose is a Workspace Markdown file as a page shows it, in the one wrapper it may have:
// hx-disable keeps htmx from acting on anything inside.
func prose(source []byte) template.HTML {
	return template.HTML(`<div class="prose" hx-disable>` + proseHTML(source) + `</div>`)
}

// frontMatterless is source without a YAML block at its start.
func frontMatterless(source []byte) []byte {
	rest, ok := bytes.CutPrefix(source, []byte("---\n"))
	if !ok {
		return source
	}
	if _, after, found := bytes.Cut(rest, []byte("\n---\n")); found {
		return after
	}
	return source
}

// firstParagraph is the first block of a document that is not a heading, for a summary.
func firstParagraph(source []byte) []byte {
	var block []string
	for line := range strings.Lines(string(frontMatterless(source))) {
		trimmed := strings.TrimSpace(line)
		heading := strings.HasPrefix(trimmed, "#")
		if trimmed == "" || heading {
			if len(block) > 0 {
				break
			}
			continue
		}
		block = append(block, line)
	}
	return []byte(strings.Join(block, ""))
}

// isParagraph reports that a block starts with plain words, so words can go before it.
func isParagraph(block []byte) bool {
	if len(block) == 0 {
		return false
	}
	node := markdown.Parser().Parse(text.NewReader(block)).FirstChild()
	return node != nil && node.Kind() == ast.KindParagraph
}

// dated is one note of notes.md: the text under a "## " heading, or what comes before the
// first one.
type dated struct{ Heading, Body string }

// notesIn splits notes.md at its "## " headings, outside fenced code.
func notesIn(source []byte) []dated {
	var out []dated
	current, fenced := dated{}, false
	flush := func() {
		if current.Body = strings.TrimSpace(current.Body); current.Heading != "" || current.Body != "" {
			out = append(out, current)
		}
	}
	for line := range strings.Lines(string(source)) {
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
		}
		if heading, ok := strings.CutPrefix(line, "## "); ok && !fenced {
			flush()
			current = dated{Heading: strings.TrimSpace(heading)}
			continue
		}
		current.Body += line
	}
	flush()
	return out
}
