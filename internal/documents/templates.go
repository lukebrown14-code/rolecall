package documents

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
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

// CheckLargeTextTemplate checks that the installed Plugin supports the managed edit
// before a Harness saves it. Builds repeat the check against their actual Template.
func CheckLargeTextTemplate(plugin string) error {
	for _, name := range []string{resumeTemplate, letterTemplate} {
		data, err := os.ReadFile(filepath.Join(plugin, templatesDir, name))
		if err != nil {
			return unusable(err)
		}
		if _, err := largeTextTemplate(name, data); err != nil {
			return err
		}
	}
	return nil
}

func largeTextTemplate(name string, data []byte) ([]byte, error) {
	standard, large := "10pt", "11pt"
	if name == letterTemplate {
		standard, large = "10.2pt", "11.2pt"
	}
	const declaration = "#set text(font: font-stack, size: "
	original := []byte(declaration + standard + `, fill: ink, lang: "en", region: "au")`)
	if bytes.Count(data, original) != 1 {
		return nil, &Failure{Kind: GateFailed, Message: fmt.Sprintf("the installed %s does not support the large_text preset", name)}
	}
	return bytes.Replace(data, original, []byte(declaration+large+`, fill: ink, lang: "en", region: "au")`), 1), nil
}
