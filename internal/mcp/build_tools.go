package mcp

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// BuildTools serves PDF builds and the Template and Workspace settings for the installed Plugin.
// Builds share the Workspace writers' turn while they read and publish.
func BuildTools(s *store.Store, plugin string) []Tool {
	b := builds{Builder: documents.Builder{Store: s, Plugin: plugin, Writers: writerFor(s).turn}, slots: make(buildSlots, maxBuilds)}
	tools := []Tool{buildDocuments(b), buildCV(b), getTemplateSettings(s), setTemplatePreset(writerFor(s), plugin)}
	// The settings tools are here for the Plugin's large_text Template check. Their
	// history needs a migrated Workspace.
	if s.Imported() {
		tools = append(tools, settingsTools(writerFor(s), plugin)...)
	}
	return inWorkspace(s, tools)
}

// builds is the Builder both tools share, and the turns their builds take on it.
type builds struct {
	documents.Builder
	slots buildSlots
}

// maxBuilds is how many builds run at once: each starts several programs.
const maxBuilds = 2

// buildSlots holds one value for each build under way.
type buildSlots chan struct{}

// take waits for a slot, and gives up when the call is cancelled. release gives it back.
func (s buildSlots) take(ctx context.Context) (release func(), err error) {
	select {
	case s <- struct{}{}:
		return func() { <-s }, nil
	case <-ctx.Done():
		return nil, errBuildCancelled
	}
}

// errBuildCancelled is what a cancelled build_documents or build_cv returns. A Build
// publishes only at its end, and not once it is cancelled.
var errBuildCancelled = &Error{Code: ExternalFailed, Reason: "the build was cancelled, so nothing was published"}

// AddTools serves further tools on a server NewServer made, for those that need more
// than the Workspace.
func AddTools(server *sdk.Server, tools []Tool) {
	for _, t := range tools {
		t.serve(server)
	}
}

type buildSettingsInput struct {
	TemplatePreset   *string `json:"template_preset,omitempty" jsonschema:"Template preset for this build only: default or large_text"`
	ResumePageTarget *int    `json:"resume_page_target,omitempty" jsonschema:"Resume page warning target for this build only, between 1 and 10"`
}

type buildDocumentsInput struct {
	buildSettingsInput
	ID           string `json:"id" jsonschema:"the Application folder, relative to jobs/ (Track/slug)"`
	SkipURLCheck bool   `json:"skip_url_check,omitempty" jsonschema:"do not fetch the links the Documents share with the Profile to see that they resolve"`
}

type buildDocumentsOutput struct {
	ID string `json:"id"`
	builtOutput
	MovedToDraft bool     `json:"moved_to_draft" jsonschema:"the Application was a Lead and is now a Draft"`
	Warnings     []string `json:"warnings,omitempty"`
}

// builtOutput is what either build reports.
type builtOutput struct {
	PDFs        []string `json:"pdfs" jsonschema:"the PDFs built, relative to the Workspace"`
	GateResults []string `json:"gate_results" jsonschema:"the lines the build reports: gates passed, warnings and page counts"`
}

func builtOf(root string, r documents.Result) builtOutput {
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

// buildDocuments is docs/reference/mcp.md's build_documents. It is Destructive because a Lead
// becomes a Draft.
func buildDocuments(b builds) Tool {
	return NewTool("build_documents", "Build an Application's Resume and Cover letter to PDF in out/, after every gate passes. A Lead becomes a Draft. "+
		"Fetches the links in the Documents that are also in the Owner's Profile, and no others: a dead one fails the build unless skip_url_check is true, "+
		"and a link not in the Profile is reported as not checked. So is a link in the Profile the Owner has not trusted, such as one a client added: the Owner must trust it in Rolecall (Profile, Links to check, Trust this link).", DestructiveWeb,
		func(ctx context.Context, in buildDocumentsInput) (buildDocumentsOutput, error) {
			var out buildDocumentsOutput
			release, err := b.slots.take(ctx)
			if err != nil {
				return out, err
			}
			defer release()
			// The store refuses a symlink again when it publishes, as one may appear meanwhile.
			folder, e := writableApplication(b.Store, in.ID)
			if e != nil {
				return out, e
			}
			if e := ownPath(b.Store.Root(), filepath.Join(folder, "out"), fs.ModeDir); e != nil {
				return out, e
			}
			var warnings []string
			if a, err := b.Store.Rescan(folder); err == nil && a != nil && a.Malformed == nil {
				// writableApplication refused the archive above, so an archived ad is never built.
				warnings = adSummaryWarnings(a.JDCompleteness, false)
			}
			result, err := b.Application(ctx, folder, documents.Options{SkipURLCheck: in.SkipURLCheck, ResumePageTarget: in.ResumePageTarget, TemplatePreset: in.TemplatePreset})
			if err != nil {
				return out, buildError(folder, err)
			}
			return buildDocumentsOutput{ID: in.ID, builtOutput: builtOf(b.Store.Root(), result), MovedToDraft: result.MovedToDraft, Warnings: warnings}, nil
		})
}

type buildCVInput struct {
	buildSettingsInput
	Name     string  `json:"name" jsonschema:"the CV cv/<name>.md, such as general"`
	Headline *string `json:"headline,omitempty" jsonschema:"the headline to print, only in the Owner's own words: one the Owner gave or approved, as no gate checks it (default: the Profile's General headline)"`
}

type buildCVOutput struct {
	Name string `json:"name"`
	builtOutput
}

// buildCV is docs/reference/mcp.md's build_cv. A CV has no Status. Its links are not checked, so it
// fetches nothing today; it is marked as reaching the web with build_documents, which is
// also what MCP assumes of a tool that does not say.
func buildCV(b builds) Tool {
	return NewTool("build_cv", "Build the CV cv/<name>.md to PDF in cv/out/<name>/, replacing the PDF there, after every gate passes. "+
		"Links in a CV are not checked.", RecordsWeb,
		func(ctx context.Context, in buildCVInput) (buildCVOutput, error) {
			var out buildCVOutput
			release, err := b.slots.take(ctx)
			if err != nil {
				return out, err
			}
			defer release()
			result, err := b.CV(ctx, in.Name, in.Headline, documents.Options{ResumePageTarget: in.ResumePageTarget, TemplatePreset: in.TemplatePreset})
			if err != nil {
				return out, buildError("", err)
			}
			return buildCVOutput{Name: in.Name, builtOutput: builtOf(b.Store.Root(), result)}, nil
		})
}

// buildCodes are the error codes for what stopped a Build.
var buildCodes = map[documents.Kind]Code{
	documents.GateFailed:     GateFailed,
	documents.ExternalFailed: ExternalFailed,
	documents.NotFound:       NotFound,
	documents.Invalid:        Invalid,
	documents.Malformed:      Malformed,
	documents.Changed:        Refused,
}

// buildError is a failed Build as a client sees it: the gate's own words, never what
// pandoc or typst printed, which quotes the document (ADR-0005). folder is the
// Application's, or "".
func buildError(folder string, err error) error {
	var failure *documents.Failure
	var path *fs.PathError
	switch {
	case errors.Is(err, context.Canceled):
		return errBuildCancelled
	case errors.Is(err, store.ErrOutsideWorkspace) && errors.As(err, &path):
		return &Error{Code: Invalid, Path: path.Path, Reason: store.ErrOutsideWorkspace.Error()}
	case !errors.As(err, &failure):
		return err
	case failure.Kind == documents.Malformed:
		return &Error{Code: Malformed, Path: filepath.Join(folder, "meta.yml"), Reason: "is malformed and was not touched"}
	case failure.Kind == documents.ExternalFailed && failure.Err != nil && failure.Detail == "" && !errors.Is(err, context.DeadlineExceeded):
		return toError(failure.Err)
	}
	reason := strings.TrimSuffix(strings.TrimSpace(failure.Message), ":")
	if failure.Detail != "" {
		reason += ". Its output is withheld because it may quote the document; build in rolecall to read it"
	}
	return &Error{Code: buildCodes[failure.Kind], Reason: reason}
}
