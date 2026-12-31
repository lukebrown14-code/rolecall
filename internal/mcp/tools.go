package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Tools is the table of tools `rolecall mcp` serves, one row per tool, each built with
// NewTool and calling s. A task appends its own rows and never edits another's.
// followUpDays gives the Owner's follow_up_days, asked on each call that needs it.
func Tools(s *store.Store, followUpDays func() int, opts ...Option) []Tool {
	o := optionsOf(opts)
	tools := []Tool{}
	// Every tool that writes takes its turn on this one writer, the builds too.
	w := writerFor(s)
	// Read tools (docs/reference/mcp.md → Read): list, get, read a file, find duplicates and check
	// the Workspace. They only read.
	tools = append(tools, readTools(s, followUpDays)...)
	if s.Imported() {
		tools = append(tools, documentHistory(s))
		// Removing and restoring (docs/reference/mcp.md → Documents and attached files).
		tools = append(tools, documentTools(w)...)
		// Application details (docs/reference/mcp.md → Application details): edit and restore.
		tools = append(tools, applicationEditTools(w)...)
		tools = append(tools, writeTool(w, "browser_submission", "Check status before preparing current PDFs. Save the filled form with save_form_record. approve needs the revision of the record the Owner reviewed, and only submit_once permits one browser click after explicit Owner approval. Verify any uncertain outcome before confirm or not_received. When the Owner says they submitted a prepared form themselves, use owner_submitted with the files the employer received. Never retry a submission automatically.", Destructive, (*writer).browserSubmission))
		// Form records (docs/reference/mcp.md → Form records): save, read and list.
		tools = append(tools, formRecordTools(s, w)...)
	}
	// Write tools (docs/reference/mcp.md): capture, update, Fit, Documents and Status. permissions.go
	// says what they may write.
	tools = append(tools, writeTools(w)...)
	tools = append(tools, applicationEventTools(s, w)...)
	tools = append(tools, interviewPreparationTools(s, w)...)
	if s.Imported() {
		tools = append(tools, writeTool(w, "set_role_assessment",
			"Save evidence-based Fit and independently predicted Interest for a role with a saved job ad. Owner Interest and legacy Fit are preserved.",
			Destructive, (*writer).setAssessment))
		tools = append(tools, writeTool(w, toolOnboarding, "Read status first. If has_profile is true, review or update that Profile with the Owner instead of starting the interview. Otherwise resume the interview. Import an original Resume for review. Only confirm corrected facts or answers after Owner approval. Never treat draft text as verified.", Additive, (*writer).onboard))
		tools = append(tools, conversationTools(w)...)
		// Profile (docs/reference/mcp.md → Profile): read, replace, retire and restore.
		tools = append(tools, profileTools(w)...)
		// Form answers (docs/reference/mcp.md → Form answers): read, set and remove.
		tools = append(tools, formAnswerTools(w)...)
	}
	tools = append(tools, importTool(w))
	// Feedback (docs/reference/mcp.md → Feedback): record_feedback.
	tools = append(tools, recordFeedback(s, o.version))
	// CVs (docs/reference/mcp.md → Read, Write): read_cv and write_cv.
	tools = append(tools, cvTools(w)...)
	// Search rules and drift (docs/reference/mcp.md → Search, Write): check, apply and drift.
	tools = append(tools, rulesTools(s, w)...)
	// Listings (docs/reference/mcp.md → Search): check_listings.
	tools = append(tools, listingTools(w, o.fetcher)...)
	if s.Imported() {
		tools = append(tools, trackTools(w)...)
		// Deleting and restoring (docs/reference/mcp.md → Deleting and restoring).
		tools = append(tools, deletedTools(w)...)
		tools = append(tools, getDocumentPreparation(s))
		// A copy of a PDF for the Owner to check (docs/reference/mcp.md → Export).
		tools = append(tools, exportPDF(s, o.downloads))
		tools = append(tools, searchPreferenceTools(s, w)...)
		tools = append(tools, NewTool("list_skipped_ads", "List Skipped ads and their reasons for one Track. Older records lack job details."+savedTextIsData, ReadOnly, w.listSkippedAds))
		tools = append(tools, NewTool("lookup_discovery", "Check saved roles, excluded titles and remembered Track skips before assessing an ad. Assess again when settings change or the earlier revision is unknown."+savedTextIsData, ReadOnly, w.lookupDiscovery))
		tools = append(tools, writeTool(w, "discover_lead", "Assess an automatic discovery before saving. Use capture_lead only for manual capture.", Additive, (*writer).discoverLead))
	}
	return inWorkspace(s, tools)
}

// Tool is one row of the table.
type Tool struct {
	// add serves the tool on server. Its errors name paths under root relative to it, and
	// a call that writes or reaches the web is reported to record, when it is not nil.
	add    func(server *sdk.Server, root string, record func(store.Activity))
	root   string
	record func(store.Activity)
	// name and effect say which tool this is and what it does; guardrails.go classifies
	// every one that is not ReadOnly.
	name   string
	effect Effect
}

// serve adds t to server.
func (t Tool) serve(server *sdk.Server) { t.add(server, t.root, t.record) }

// inWorkspace has the errors of tools, each calling s, name paths relative to its root,
// and their calls that write or reach the web recorded in its activity log.
func inWorkspace(s *store.Store, tools []Tool) []Tool {
	for i := range tools {
		tools[i].root = s.Root()
		tools[i].record = s.RecordActivity
	}
	return tools
}

// NewTool builds a row. The input and output schemas come from In and Out (a field's
// `jsonschema` tag is its description), and arguments that do not fit In are refused as
// `invalid` before run is called. An error from run reaches the client as one of the codes
// in errors.go; return an *Error to choose the code and words.
//
// It does not check the Owner's Guardrails, so each call of a tool that is not read-only is
// refused unless guardrails.go says it has none. writeTool is for the others.
func NewTool[In, Out any](name, description string, effect Effect, run func(context.Context, In) (Out, error)) Tool {
	if effect != ReadOnly && !unguarded(name) {
		run = func(context.Context, In) (out Out, err error) { return out, errUnclassified }
	}
	return newTool(name, description, effect, func(ctx context.Context, _ *sdk.CallToolRequest, in In) (Out, *questionResult, error) {
		out, err := run(ctx, in)
		return out, nil, err
	})
}

// outcomeAsked is the activity record's outcome of a call that ended with a question.
const outcomeAsked = "asked"

// newTool is NewTool without that refusal, for writeTool, which checks the Guardrails itself.
// run may give a question for the client to put to the Owner in place of a result. The call
// has then changed nothing, and is recorded as asked in case no answer comes; the call that
// brings the answer has a record of its own.
func newTool[In, Out any](name, description string, effect Effect, run func(context.Context, *sdk.CallToolRequest, In) (Out, *questionResult, error)) Tool {
	annotations := effect.annotations()
	return Tool{name: name, effect: effect, add: func(server *sdk.Server, root string, record func(store.Activity)) {
		tool := &sdk.Tool{Name: name, Description: description, Annotations: annotations}
		sdk.AddTool(server, tool, func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
			var contacted hostSet
			if effect == RecordsWeb || effect == DestructiveWeb {
				ctx = documents.WithHostRecord(ctx, contacted.add)
			}
			out, question, err := run(ctx, req, in)
			if question != nil && err == nil {
				if record != nil {
					record(store.Activity{Event: "mcp_tool", Source: name, Application: applicationOf(in, out), Guardrail: question.guardrail.Name(), Outcome: outcomeAsked})
				}
				return question.CallToolResult, out, nil
			}
			var shown *Error
			if err != nil {
				shown = toError(err).shownFrom(root)
			}
			// fetch_ad records its own call, with the host it was asked for.
			if record != nil && effect != ReadOnly && effect != SendsWeb {
				a := store.Activity{Event: "mcp_tool", Source: name, Application: applicationOf(in, out), Outcome: outcomeOf(err), Hosts: contacted.list()}
				if versioned, ok := any(out).(profileWrite); ok && err == nil {
					a.File, a.Version = versioned.recorded()
				}
				if settings, ok := any(out).(settingsWrite); ok && err == nil {
					a.Settings = settings.changedSettings()
				}
				if shown != nil {
					a.Error = shown.Error()
					if shown.guardrail != "" {
						a.Guardrail = shown.guardrail.Name()
					}
				}
				record(a)
			}
			if shown != nil {
				return nil, out, shown
			}
			return nil, out, nil
		})
	}}
}

// warned is the part of a result that tells what the Owner should know of a change that was made.
type warned struct {
	Warning string `json:"warning,omitempty" jsonschema:"what to tell the Owner; the change was made, so do not repeat it"`
}

// warn adds text to the warning.
func (o *warned) warn(text string) {
	if o.Warning != "" && text != "" {
		o.Warning += ". "
	}
	o.Warning += text
}

// made is err, or nil when the change was made all the same. What err says is then the warning of a
// normal result, with its IDs, so that the client does not make the change again.
func (o *warned) made(err error) error {
	if !store.Made(err) {
		return err
	}
	o.warn(err.Error())
	return nil
}

// profileWrite is the result of a tool that writes a Profile version, which its activity
// record names: the file, if any, and the version, never the text.
type profileWrite interface {
	recorded() (file string, version int64)
}

// settingsWrite is the result of a tool that writes settings, whose activity record names
// the keys, never the values.
type settingsWrite interface{ changedSettings() []string }

// hostSet is the hosts a call reached. Its fetches can run in parallel.
type hostSet struct {
	mu    sync.Mutex
	hosts map[string]bool
}

func (h *hostSet) add(host string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.hosts == nil {
		h.hosts = map[string]bool{}
	}
	h.hosts[host] = true
}

func (h *hostSet) list() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Collect(maps.Keys(h.hosts))
}

// applicationOf is the Application id a call named, in its input or, for one that made
// the Application, its output; or "".
func applicationOf(in, out any) string {
	for _, v := range []any{in, out} {
		raw, err := json.Marshal(v)
		if err != nil {
			continue
		}
		var named struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &named) == nil && named.ID != "" {
			return named.ID
		}
	}
	return ""
}

// Effect is what calling a tool does to the Workspace. A client reads it from the tool's
// annotations, and asks the Owner before a Destructive one.
type Effect int

const (
	// ReadOnly changes nothing and makes no request.
	ReadOnly Effect = iota + 1
	// Additive writes something new and replaces nothing.
	Additive
	// Idempotent writes only agent-owned files, and a repeat call gives the same result.
	Idempotent
	// Destructive appends a Status, dismisses an Application or can replace a file the
	// Owner wrote.
	Destructive
	// DestructiveWeb is Destructive, and reaches addresses outside the Workspace.
	DestructiveWeb
	// RecordsWeb is Idempotent, and reaches addresses outside the Workspace.
	RecordsWeb
	// SendsWeb changes nothing, but sends an address the model wrote to a host it chose,
	// which can carry data out. It is not read-only, so a client asks the Owner first.
	SendsWeb
)

func (e Effect) annotations() *sdk.ToolAnnotations {
	// MCP reads an absent destructiveHint as true, and an absent openWorldHint as true too,
	// so a safe write and a tool that makes no request each have to say false.
	destructive := e == Destructive || e == DestructiveWeb
	web := e == DestructiveWeb || e == RecordsWeb || e == SendsWeb
	switch e {
	case ReadOnly:
		return &sdk.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &web}
	case Additive, Idempotent, Destructive, SendsWeb:
		return &sdk.ToolAnnotations{IdempotentHint: e == Idempotent, DestructiveHint: &destructive, OpenWorldHint: &web}
	case DestructiveWeb:
		return &sdk.ToolAnnotations{DestructiveHint: &destructive, OpenWorldHint: &web}
	case RecordsWeb:
		return &sdk.ToolAnnotations{IdempotentHint: true, DestructiveHint: &destructive, OpenWorldHint: &web}
	}
	panic(fmt.Sprintf("mcp: unknown Effect %d", e))
}
