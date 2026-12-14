package mcp

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/build"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// BuildTools are build_documents and build_cv (docs/mcp.md → Write): the Build
// (internal/build) with the Templates of the Plugin folder plugin. They share the write
// tools' lock while they read and publish (build.Builder.Writers).
func BuildTools(s *store.Store, plugin string) []Tool {
	builder := build.Builder{Store: s, Plugin: plugin, Writers: &writerFor(s).mu}
	return []Tool{buildDocuments(builder), buildCV(builder)}
}

// AddTools serves further tools on a server NewServer made, for those that need more
// than the Workspace.
func AddTools(server *sdk.Server, tools []Tool) {
	for _, t := range tools {
		t.add(server)
	}
}

type buildDocumentsInput struct {
	ID           string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	SkipURLCheck bool   `json:"skip_url_check,omitempty" jsonschema:"do not check that the URLs in the Documents resolve"`
}

type buildDocumentsOutput struct {
	ID string `json:"id"`
	builtOutput
	MovedToDraft bool `json:"moved_to_draft" jsonschema:"the Application was a Lead and is now a Draft"`
}

// builtOutput is what either build reports.
type builtOutput struct {
	PDFs        []string `json:"pdfs" jsonschema:"the PDFs built, relative to the Workspace"`
	GateResults []string `json:"gate_results" jsonschema:"the lines the build reports: gates passed, warnings and page counts"`
}

func builtOf(root string, r build.Result) builtOutput {
	out := builtOutput{PDFs: []string{}, GateResults: []string{}}
	// The Build names the PDFs by absolute path.
	if abs, err := store.Absolute(root); err == nil {
		root = abs
	}
	for _, pdf := range r.PDFs {
		if rel, err := filepath.Rel(root, pdf); err == nil {
			pdf = filepath.ToSlash(rel)
		}
		out.PDFs = append(out.PDFs, pdf)
	}
	for _, note := range r.Notes {
		out.GateResults = append(out.GateResults, strings.TrimSpace(note))
	}
	return out
}

// buildDocuments is docs/mcp.md's build_documents. It is Destructive because a Lead
// becomes a Draft.
func buildDocuments(b build.Builder) Tool {
	return NewTool("build_documents", "Build an Application's Resume and Cover letter to PDF in out/, after every gate passes. A Lead becomes a Draft. A dead link fails the build unless skip_url_check is true.", Destructive,
		func(ctx context.Context, in buildDocumentsInput) (buildDocumentsOutput, error) {
			var out buildDocumentsOutput
			folder, e := resolveApplicationID(b.Store.Root(), in.ID)
			if e != nil {
				return out, e
			}
			result, err := b.Application(ctx, folder, build.Options{SkipURLCheck: in.SkipURLCheck})
			if err != nil {
				return out, buildError(folder, err)
			}
			return buildDocumentsOutput{ID: in.ID, builtOutput: builtOf(b.Store.Root(), result), MovedToDraft: result.MovedToDraft}, nil
		})
}

type buildCVInput struct {
	Name     string  `json:"name" jsonschema:"the CV cv/<name>.md, such as general"`
	Headline *string `json:"headline,omitempty" jsonschema:"the headline to print (default: the Profile's General headline)"`
}

type buildCVOutput struct {
	Name string `json:"name"`
	builtOutput
}

// buildCV is docs/mcp.md's build_cv. A CV has no Status.
func buildCV(b build.Builder) Tool {
	return NewTool("build_cv", "Build the CV cv/<name>.md to PDF in cv/out/<name>/, replacing the PDF there, after every gate passes.", Idempotent,
		func(ctx context.Context, in buildCVInput) (buildCVOutput, error) {
			var out buildCVOutput
			result, err := b.CV(ctx, in.Name, in.Headline)
			if err != nil {
				return out, buildError("", err)
			}
			return buildCVOutput{Name: in.Name, builtOutput: builtOf(b.Store.Root(), result)}, nil
		})
}

// buildCodes are the error codes for what stopped a Build.
var buildCodes = map[build.Kind]Code{
	build.GateFailed:     GateFailed,
	build.ExternalFailed: ExternalFailed,
	build.NotFound:       NotFound,
	build.Invalid:        Invalid,
	build.Malformed:      Malformed,
	build.Changed:        Refused,
}

// buildError is a failed Build as a client sees it: the gate's own words, never what
// pandoc or typst printed, which quotes the document (ADR-0005). folder is the
// Application's, or "".
func buildError(folder string, err error) error {
	var failure *build.Failure
	var path *fs.PathError
	switch {
	case errors.Is(err, store.ErrOutsideWorkspace) && errors.As(err, &path):
		return &Error{Code: Invalid, Path: path.Path, Reason: store.ErrOutsideWorkspace.Error()}
	case !errors.As(err, &failure):
		return err
	case failure.Kind == build.Malformed:
		return &Error{Code: Malformed, Path: filepath.Join(folder, "meta.yml"), Reason: "is malformed and was not touched"}
	case failure.Kind == build.ExternalFailed && failure.Err != nil && failure.Detail == "" && !errors.Is(err, context.DeadlineExceeded):
		return toError(failure.Err)
	}
	reason := strings.TrimSuffix(strings.TrimSpace(failure.Message), ":")
	if failure.Detail != "" {
		reason += ". Its output is withheld because it may quote the document; build in rolecall to read it"
	}
	return &Error{Code: buildCodes[failure.Kind], Reason: reason}
}
