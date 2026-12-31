package mcp

import (
	"bytes"
	"context"
	"errors"
	"os"

	"github.com/lukebrown14-code/rolecall/internal/downloads"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// maxCopies is how many numbered names export_pdf tries before it gives up.
const maxCopies = 100

type exportPDFInput struct {
	ID       string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	Document string `json:"document" jsonschema:"resume or cover-letter"`
	Source   string `json:"source,omitempty" jsonschema:"build (default): the last build; prepared: the file staged for a prepared submission; sent: the files already sent"`
}

type exportPDFOutput struct {
	ID        string   `json:"id"`
	Paths     []string `json:"paths" jsonschema:"the new files in the Owner's Downloads folder"`
	OutOfDate bool     `json:"out_of_date" jsonschema:"the PDF no longer shows the Document; never set for sent files"`
	Warning   string   `json:"warning,omitempty"`
}

// exportPDF is docs/reference/mcp.md's export_pdf. It writes outside the Workspace, so the
// call names no folder and no file, and nothing there is ever replaced.
func exportPDF(s *store.Store, folder func() (string, error)) Tool {
	return NewTool("export_pdf", "Copy an Application's Resume or Cover letter PDF to the Owner's Downloads folder, only when the Owner asks. "+
		"Never replaces a file: a taken name gets a number. Takes no destination or filename.", Additive,
		func(_ context.Context, in exportPDFInput) (exportPDFOutput, error) {
			out := exportPDFOutput{ID: in.ID, Paths: []string{}}
			if in.Document != store.AttachedResume && in.Document != store.AttachedCoverLetter {
				return out, &Error{Code: Invalid, Reason: "document must be resume or cover-letter"}
			}
			source := in.Source
			if source == "" {
				source = store.PDFBuild
			}
			missing := map[string]string{
				store.PDFBuild:    "there is no built PDF of this Document: build_documents makes one",
				store.PDFPrepared: "no prepared submission holds a PDF of this Document",
				store.PDFSent:     "the sent files hold no PDF of this Document",
			}[source]
			if missing == "" {
				return out, &Error{Code: Invalid, Reason: "source must be build, prepared or sent"}
			}
			application, e := readableApplicationID(s, in.ID)
			if e != nil {
				return out, e
			}
			pdfs, err := s.PDFs(application, in.Document, source)
			var gone *store.SentMissingError
			if errors.As(err, &gone) {
				return out, &Error{Code: NotFound, Reason: gone.Error()}
			}
			if err != nil {
				return out, err
			}
			if len(pdfs) == 0 {
				return out, &Error{Code: NotFound, Reason: missing}
			}
			if folder == nil {
				return out, &Error{Code: Refused, Reason: "there is no Downloads folder to save in"}
			}
			dir, err := folder()
			if err != nil {
				return out, &Error{Code: Refused, Reason: "the Downloads folder could not be read from config.toml: tell the Owner"}
			}
			for _, pdf := range pdfs {
				saved, err := saveNew(dir, pdf)
				if err != nil {
					// All or nothing, so that a retry does not copy the first ones again.
					for _, made := range out.Paths {
						err = errors.Join(err, os.Remove(made))
					}
					out.Paths = []string{}
					return out, err
				}
				out.Paths = append(out.Paths, saved)
				out.OutOfDate = out.OutOfDate || pdf.OutOfDate
			}
			if out.OutOfDate {
				out.Warning = "this PDF is older than the Document, or no longer matches it: tell the Owner"
			}
			return out, nil
		})
}

// saveNew copies pdf into dir under the first of its numbered names that nothing has.
func saveNew(dir string, pdf store.PDFCopy) (string, error) {
	for n := 1; n <= maxCopies; n++ {
		dst, _, outcome, err := downloads.Copy(dir, downloads.Numbered(pdf.Name, n), bytes.NewReader(pdf.Data), downloads.Ask)
		var dirErr *downloads.DirError
		if errors.As(err, &dirErr) {
			return "", &Error{Code: Refused, Reason: dirErr.Error()}
		}
		if err != nil || outcome == downloads.Saved {
			return dst, err
		}
	}
	return "", &Error{Code: Refused, Reason: "the Downloads folder already holds too many files of this name"}
}
