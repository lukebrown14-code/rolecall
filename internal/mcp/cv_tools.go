package mcp

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// cvTools is write_cv (docs/mcp.md → Write); build_cv is one of BuildTools. It is
// Destructive because it can replace a CV the Owner wrote, which nothing puts back.
func cvTools(w *writer) []Tool {
	return []Tool{
		writeTool(w, "write_cv", "Write the CV cv/<name>.md, a resume for no Application, from the Profile. "+
			"Refused when that CV is already there, unless replace is set. build_cv builds it.",
			Destructive, w.writeCV),
	}
}

type writeCVInput struct {
	Name     string `json:"name" jsonschema:"the CV cv/<name>.md, such as general: letters, digits, - and _"`
	Markdown string `json:"markdown" jsonschema:"the whole file"`
	Replace  bool   `json:"replace,omitempty" jsonschema:"replace the CV of that name; pass it only for a CV the Owner asked to have changed"`
}

type writeCVOutput struct {
	Name     string `json:"name"`
	Path     string `json:"path" jsonschema:"the file written, relative to the Workspace"`
	Replaced bool   `json:"replaced" jsonschema:"a CV of that name was there before"`
}

// writeCV is docs/mcp.md's write_cv. It takes the names build_cv does, and the Markdown
// write_document does.
func (w *writer) writeCV(in writeCVInput) (writeCVOutput, error) {
	var out writeCVOutput
	name, ok := store.CVName(in.Name)
	if !ok {
		return out, &Error{Code: Invalid, Reason: "name must name a CV in cv/, such as general: letters, digits, - and _"}
	}
	if e := allowedMarkdown("markdown", in.Markdown); e != nil {
		return out, e
	}
	root := w.store.Root()
	dir := filepath.Join(root, "cv")
	path := filepath.Join(dir, name+".md")
	if e := ownPath(root, dir, fs.ModeDir); e != nil {
		return out, e
	}
	if e := ownPath(root, path, 0); e != nil {
		return out, e
	}
	replaced, err := w.store.WriteCV(name, []byte(strings.TrimRight(in.Markdown, "\n")+"\n"), in.Replace)
	var spelling *store.CVSpellingError
	switch {
	case errors.Is(err, store.ErrCVExists):
		return out, &Error{Code: Refused, Path: path, Reason: "is already there, so it was not replaced. It may be the Owner's own writing: " +
			"set replace only when the Owner asked for this CV to be changed, or use another name"}
	case errors.As(err, &spelling):
		return out, &Error{Code: Refused, Path: filepath.Join(dir, spelling.Name+".md"), Reason: "is there in other capitals: use the name " + spelling.Name}
	case err != nil:
		return out, about(path, err)
	}
	return writeCVOutput{Name: name, Path: "cv/" + name + ".md", Replaced: replaced}, nil
}
