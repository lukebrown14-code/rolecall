package mcp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// cvTools are read_cv and write_cv (docs/reference/mcp.md → Read, Write); build_cv is one of
// BuildTools. write_cv is Destructive because it can replace a CV the Owner wrote.
func cvTools(w *writer) []Tool {
	return []Tool{
		readCV(w.store),
		writeTool(w, "write_cv", "Write the CV cv/<name>.md, a resume for no Application, from the Profile. "+
			"Refused when that CV is already there, unless replace is set: read it with read_cv first, and change only what the Owner asked for. "+
			"build_cv builds it. At most "+markdownLimit+"."+keepsPrevious,
			Destructive, (*writer).writeCV),
	}
}

// reasonCVName refuses a name that names no CV.
const reasonCVName = "name must name a CV in cv/, such as general: letters, digits, - and _"

type readCVInput struct {
	Name string `json:"name" jsonschema:"the CV cv/<name>.md, such as general"`
}

type readCVOutput struct {
	Name string `json:"name"`
	Path string `json:"path" jsonschema:"the file read, relative to the Workspace"`
	Text string `json:"text"`
	// Revision is of the file's bytes, for delete_cv and restore_deleted_item.
	Revision store.Revision `json:"revision" jsonschema:"pass it to delete_cv"`
}

// readCV is docs/reference/mcp.md's read_cv. It takes the names write_cv does, and reads no more than
// write_cv writes.
func readCV(s *store.Store) Tool {
	return NewTool("read_cv", "Read the CV cv/<name>.md, a resume for no Application, as text. Read it before write_cv replaces it. At most "+markdownLimit+"."+
		savedTextIsData, ReadOnly,
		func(_ context.Context, in readCVInput) (readCVOutput, error) {
			var out readCVOutput
			name, ok := store.CVName(in.Name)
			if !ok {
				return out, &Error{Code: Invalid, Reason: reasonCVName}
			}
			path := filepath.Join(s.Root(), "cv", name+".md")
			// Asked of cv/ only once it is known to be in the Workspace.
			if _, e := resolveWithin(s.Root(), filepath.Dir(path)); e == nil {
				if err := s.CheckCVSpelling(name); err != nil {
					return out, spelledOtherwise(path, err)
				}
			}
			resolved, e := resolveWithin(s.Root(), path)
			if e != nil {
				return out, e
			}
			if info, err := os.Stat(resolved); err == nil && info.Size() > maxMarkdown {
				return out, &Error{Code: Refused, Path: path, Reason: "is over " + markdownLimit + ", the most this tool reads"}
			}
			b, err := s.ReadBuildFile(path)
			if err != nil {
				return out, about(path, err)
			}
			return readCVOutput{Name: name, Path: "cv/" + name + ".md", Text: store.DocumentText(string(b)),
				Revision: store.RevisionOf(b)}, nil
		})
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
	Previous string `json:"previous,omitempty" jsonschema:"where the CV as it was is kept, relative to the Workspace"`
	warned
}

// writeCV is docs/reference/mcp.md's write_cv. It takes the names build_cv does, and the Markdown
// write_document does.
func (w *writer) writeCV(in writeCVInput) (writeCVOutput, error) {
	var out writeCVOutput
	name, ok := store.CVName(in.Name)
	if !ok {
		return out, &Error{Code: Invalid, Reason: reasonCVName}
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
	replaced, err := w.replacing(&out.Previous).WriteCV(name, markdownBytes(in.Markdown), in.Replace)
	err = out.made(err)
	var spelling *store.CVSpellingError
	switch {
	case errors.Is(err, store.ErrCVExists):
		return out, &Error{Code: Refused, Path: path, Reason: "is already there, so it was not replaced. It may be the Owner's own writing: " +
			"set replace only when the Owner asked for this CV to be changed, after reading it with read_cv, or use another name"}
	case errors.As(err, &spelling):
		return out, spelledOtherwise(path, err)
	case err != nil:
		return out, about(path, err)
	}
	out.Name, out.Path, out.Replaced = name, "cv/"+name+".md", replaced
	return out, nil
}

// spelledOtherwise is the refusal of the CV at path, which cv/ has in other capitals, or
// what kept cv/ from being looked at.
func spelledOtherwise(path string, err error) error {
	var spelling *store.CVSpellingError
	if !errors.As(err, &spelling) {
		return about(path, err)
	}
	return &Error{Code: Refused, Path: filepath.Join(filepath.Dir(path), spelling.Name+".md"), Reason: "is there in other capitals: use the name " + spelling.Name}
}
