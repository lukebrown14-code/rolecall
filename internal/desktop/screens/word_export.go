package screens

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"golang.org/x/net/html"
)

const (
	wordExportPath = "/files/word"
	wordMIME       = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	wordNS         = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	wordRelNS      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	packageRelNS   = "http://schemas.openxmlformats.org/package/2006/relationships"
)

var wordMarkdown = newMarkdown(0)

var wordLabels = map[string]string{fileResume: "Resume", fileLetter: "Cover Letter"}

func (a *app) wordDownload(w http.ResponseWriter, q *http.Request, downloads *template.Template) {
	query := q.URL.Query()
	name := query.Get(fieldName)
	label := wordLabels[name]
	r, ok := a.chosen(query.Get(paramApp))
	if !ok || label == "" {
		http.NotFound(w, q)
		return
	}
	var data []byte
	var err error
	if query.Has("version") {
		id := versionID(q, "version")
		if id <= 0 {
			http.NotFound(w, q)
			return
		}
		data, err = a.workspace.ReadDocumentVersion(r.Folder, name, id)
	} else {
		data, err = a.workspace.ReadText(r.Folder, name)
	}
	if errors.Is(err, store.ErrTextTooLarge) || len(data) > store.MaxTextSize {
		http.Error(w, "This document is too large to export to Word.", http.StatusUnprocessableEntity)
		return
	}
	if err != nil {
		http.NotFound(w, q)
		return
	}
	doc, err := makeWord([]byte(store.DocumentText(string(data))))
	if err != nil {
		http.Error(w, "Could not export this document to Word.", http.StatusUnprocessableEntity)
		return
	}
	filename := strings.Join(strings.Fields(r.Company+" "+r.Title+" "+label), " ") + ".docx"
	if downloads != nil {
		a.saveDownload(w, q, downloads, filename, bytes.NewReader(doc))
		return
	}
	w.Header().Set("Content-Disposition", attachmentHeader(filename))
	w.Header().Set("Content-Type", wordMIME)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(doc)
}

// makeWord packages the visible Markdown content as editable Word paragraphs and runs.
func makeWord(source []byte) ([]byte, error) {
	var rendered bytes.Buffer
	if err := wordMarkdown.Convert(frontMatterless(source), &rendered); err != nil {
		return nil, err
	}
	tree, err := html.Parse(&rendered)
	if err != nil {
		return nil, err
	}
	var doc wordParagraphs
	doc.walk(tree, "")
	doc.end()
	if doc.body.Len() == 0 {
		return nil, errors.New("empty document")
	}
	parts := []struct{ name, content string }{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`},
		{"_rels/.rels", wordRelationship("officeDocument", "word/document.xml")},
		{"word/_rels/document.xml.rels", wordRelationship("styles", "styles.xml")},
		{"word/styles.xml", wordStyles()},
		{"word/document.xml", `<w:document xmlns:w="` + wordNS + `"><w:body>` + doc.body.String() + `</w:body></w:document>`},
	}
	var output bytes.Buffer
	z := zip.NewWriter(&output)
	for _, part := range parts {
		entry, err := z.Create(part.name)
		if err != nil {
			return nil, err
		}
		if _, err := fmt.Fprint(entry, xml.Header, part.content); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func wordRelationship(kind, target string) string {
	return `<Relationships xmlns="` + packageRelNS + `"><Relationship Id="rId1" Type="` +
		wordRelNS + kind + `" Target="` + target + `"/></Relationships>`
}

func wordStyles() string {
	var styles strings.Builder
	fmt.Fprintf(&styles, `<w:styles xmlns:w="%s"><w:style w:type="paragraph" w:default="1" w:styleId="Normal">
<w:name w:val="Normal"/><w:pPr><w:spacing w:after="120"/></w:pPr>
<w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="22"/></w:rPr></w:style>`, wordNS)
	for level, size := range []int{36, 28, 24, 22, 22, 22} {
		fmt.Fprintf(&styles, `<w:style w:type="paragraph" w:styleId="Heading%d">
<w:name w:val="heading %d"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/>
<w:pPr><w:keepNext/><w:keepLines/><w:spacing w:before="180"/><w:outlineLvl w:val="%d"/></w:pPr>
<w:rPr><w:b/><w:sz w:val="%d"/></w:rPr></w:style>`, level+1, level+1, level, size)
	}
	styles.WriteString(`</w:styles>`)
	return styles.String()
}

type wordParagraphs struct {
	body, runs strings.Builder
	style      string
}

func (p *wordParagraphs) end() {
	if p.runs.Len() == 0 {
		return
	}
	p.body.WriteString(`<w:p>`)
	if p.style != "" {
		fmt.Fprintf(&p.body, `<w:pPr><w:pStyle w:val="%s"/></w:pPr>`, p.style)
	}
	p.body.WriteString(p.runs.String())
	p.body.WriteString(`</w:p>`)
	p.runs.Reset()
}

func (p *wordParagraphs) run(value, properties string) {
	if value == "" || (p.runs.Len() == 0 && strings.TrimSpace(value) == "") {
		return
	}
	p.runs.WriteString(`<w:r>`)
	if properties != "" {
		p.runs.WriteString(`<w:rPr>` + properties + `</w:rPr>`)
	}
	p.runs.WriteString(`<w:t xml:space="preserve">`)
	_ = xml.EscapeText(&p.runs, []byte(value))
	p.runs.WriteString(`</w:t></w:r>`)
}

func (p *wordParagraphs) walk(n *html.Node, properties string) {
	if n.Type == html.TextNode {
		// Goldmark emits soft wraps as linefeeds. In Word these read as spaces.
		if n.Data != "\n" {
			p.run(strings.ReplaceAll(n.Data, "\n", " "), properties)
		}
		return
	}
	switch n.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		p.end()
		p.style = "Heading" + n.Data[1:]
		defer func() { p.end(); p.style = "" }()
	case "p", "tr", "pre":
		p.end()
		defer p.end()
	case "ul", "ol":
		p.list(n, properties)
		return
	case "strong", "th":
		properties += `<w:b/>`
	case "em":
		properties += `<w:i/>`
	case "br":
		p.runs.WriteString(`<w:r><w:br/></w:r>`)
	case "img":
		for _, attr := range n.Attr {
			if attr.Key == "alt" {
				p.run(attr.Val, properties)
			}
		}
	}
	if (n.Data == "th" || n.Data == "td") && p.runs.Len() != 0 {
		p.runs.WriteString(`<w:r><w:tab/></w:r>`)
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		p.walk(child, properties)
	}
}

func (p *wordParagraphs) list(n *html.Node, properties string) {
	p.end()
	number := 1
	for _, attr := range n.Attr {
		if attr.Key == "start" {
			_, _ = fmt.Sscan(attr.Val, &number)
		}
	}
	for item := n.FirstChild; item != nil; item = item.NextSibling {
		if item.Data != "li" {
			continue
		}
		marker := "• "
		if n.Data == "ol" {
			marker = fmt.Sprintf("%d. ", number)
			number++
		}
		p.run(marker, "")
		for child := item.FirstChild; child != nil; child = child.NextSibling {
			if child.Data == "p" && child == item.FirstChild {
				// A loose list wraps the first line in a paragraph.
				for inline := child.FirstChild; inline != nil; inline = inline.NextSibling {
					p.walk(inline, properties)
				}
				p.end()
				continue
			}
			p.walk(child, properties)
		}
		p.end()
	}
}
