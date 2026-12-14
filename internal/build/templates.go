package build

import (
	"bytes"
	"strings"
)

// TemplateFile is one Template a document is built from: the file the Build uses and
// the Plugin's own. Path equals ShippedPath when the Workspace has no copy.
type TemplateFile struct {
	Name              string // brand.typ, resume.typ or cover-letter.typ
	Path, ShippedPath string
	Data, ShippedData []byte
}

// TemplateHint says what to do when a PDF failure may come from the Template: it names
// the Workspace copies this document builds from that differ from the Plugin's, and is
// "" when none does.
func TemplateHint(letter bool, files []TemplateFile) string {
	document := "resume.typ"
	if letter {
		document = "cover-letter.typ"
	}
	var differing []string
	for _, name := range []string{"brand.typ", document} {
		for _, f := range files {
			if f.Name == name && f.Path != f.ShippedPath && !bytes.Equal(f.Data, f.ShippedData) {
				differing = append(differing, "      "+f.Path+"\n        differs from "+f.ShippedPath)
			}
		}
	}
	if len(differing) == 0 {
		return ""
	}
	return "\n  This Workspace builds from its own Template, which Plugin updates do not reach:\n" +
		strings.Join(differing, "\n") +
		"\n  Compare the two and copy over the fixes, or rename your copy to build with the" +
		" Plugin's."
}
