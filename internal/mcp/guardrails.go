package mcp

import (
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// How each tool that is not read-only is guarded (ADR-0024, docs/reference/mcp.md → Guardrails).
// A tool is covered by one of the six Guardrails, is everyday work, or has its own approval.
// checkGuardrails holds a call to the modes the Owner set, for every tool at once.

// Guardrail is one of the six Guardrails the Owner sets a mode on.
type Guardrail = store.Guardrail

const (
	GuardrailProfile      = store.GuardrailProfile
	GuardrailFormAnswers  = store.GuardrailFormAnswers
	GuardrailApplications = store.GuardrailApplications
	GuardrailDocuments    = store.GuardrailDocuments
	GuardrailTracks       = store.GuardrailTracks
	GuardrailSettings     = store.GuardrailSettings
)

// GuardKind says how a call is guarded.
type GuardKind int

const (
	// Reads changes nothing, so it is never guarded.
	Reads GuardKind = iota + 1
	// Everyday is everyday work, which has no Guardrail.
	Everyday
	// OwnApproval has its own approval, which no mode skips.
	OwnApproval
	// Guarded is covered by the Guardrails named in Guarding.Guardrails.
	Guarded
)

// Guarding is how one call is guarded. A call under more than one Guardrail takes the
// stricter mode. Guardrails is empty for any other kind. A Guarded call with no Guardrail is
// always refused, with Err when that says why: the Workspace could not be read, or the call
// names nothing that is there.
type Guarding struct {
	Kind       GuardKind
	Guardrails []Guardrail
	Err        error
}

func covered(g ...Guardrail) Guarding { return Guarding{Kind: Guarded, Guardrails: g} }

func kind(k GuardKind) Guarding { return Guarding{Kind: k} }

// classification is how the calls of one tool are guarded: every call the same way, or each
// as perCall works out from the Workspace as it is now and the call's input (the value the
// tool's In type holds).
type classification struct {
	every   Guarding
	perCall func(s *store.Store, in any) Guarding
}

// guardings is the classification of every tool that is not read-only, by name. A tool
// missing from it fails TestAToolThatIsNotReadOnlyNeedsAGuarding.
var guardings = map[string]classification{}

// unguarded reports that every call of the tool called name is everyday work or has its own
// approval. Only such a tool may be served without writeTool, which is what checks the modes.
func unguarded(name string) bool {
	c, ok := guardings[name]
	return ok && c.perCall == nil && (c.every.Kind == Everyday || c.every.Kind == OwnApproval)
}

func init() {
	for guardrail, names := range map[Guardrail][]string{
		GuardrailProfile:      {"replace_profile_file", "replace_profile_section", "capture_evidence", "correct_evidence", "retire_evidence"},
		GuardrailFormAnswers:  {"capture_form_answer", "correct_form_answer", "set_form_answer", "remove_form_answer"},
		GuardrailApplications: {"update_application", "edit_application", "set_interest", "edit_notes", "move_application", "apply_rules", "save_application_event", "restore_application_version"},
		GuardrailDocuments: {"delete_document", "restore_document_version", "attach_file", "remove_attached_file", "delete_cv",
			"attach_general_cv_file", "remove_general_cv_file"},
		GuardrailTracks: {"create_track", "rename_track", "reorder_tracks", "set_track_paused", "delete_track", "save_target_role",
			"delete_target_role", "save_track_positioning", "apply_track_suggestion"},
		GuardrailSettings: {"save_search_preferences", "update_settings", "edit_source", "restore_setting", "set_template_preset"},
	} {
		for _, name := range names {
			guardings[name] = classification{every: covered(guardrail)}
		}
	}
	for _, name := range []string{"capture_lead", "discover_lead", "import_applications", "update_jd", "set_fit", "set_role_assessment",
		"write_document", "write_cv", "build_documents", "build_cv", "run_sweep", "check_listings", "fetch_ad", "record_manual_search",
		"save_interview_preparation", "save_form_record", "record_feedback",
		// export_pdf copies a PDF out to Downloads and changes nothing in the Workspace.
		"export_pdf",
		// document_history only records the versions of files it finds changed outside Rolecall.
		"document_history"} {
		guardings[name] = classification{every: kind(Everyday)}
	}
	guardings["browser_submission"] = classification{every: kind(OwnApproval)}

	// profile_onboarding's status action only reads. Its other actions are everyday work
	// until the Workspace has Profile text or has recorded a professional fact, and fall
	// under Profile from then on, as they do when that cannot be read. No other tool is
	// exempt. writer.interviewing lets the first interview finish.
	guardings[toolOnboarding] = classification{perCall: func(s *store.Store, in any) Guarding {
		if call, ok := in.(onboardingInput); ok && call.Action == actionStatus {
			return kind(Reads)
		}
		if begun, err := s.ProfileBegun(); err == nil && !begun {
			return kind(Everyday)
		}
		return covered(GuardrailProfile)
	}}
	// A restore takes the Guardrail of what it restores.
	guardings["restore_profile_version"] = classification{perCall: func(_ *store.Store, in any) Guarding {
		if call, ok := in.(restoreProfileInput); ok && call.File == formAnswersName {
			return covered(GuardrailFormAnswers)
		}
		return covered(GuardrailProfile)
	}}
	guardings["restore_deleted_item"] = classification{perCall: func(s *store.Store, in any) Guarding {
		call, _ := in.(restoreDeletedInput)
		items, err := s.DeletedItems()
		if err != nil {
			return Guarding{Kind: Guarded, Err: err}
		}
		for _, item := range items {
			if item.ID != call.DeletedItem {
				continue
			}
			switch item.Kind {
			case store.DeletedCV, store.DeletedCVFile:
				return covered(GuardrailDocuments)
			case store.DeletedTrack, store.DeletedRole:
				return covered(GuardrailTracks)
			case store.DeletedSource:
				return covered(GuardrailSettings)
			}
		}
		return Guarding{Kind: Guarded, Err: deletedError("", store.ErrNoDeletedItem)}
	}}
}

// guardingOf is how calling the tool called name with in is guarded, read from s as it is
// now. It reports ok false for a tool that has no classification.
func guardingOf(s *store.Store, name string, in any) (Guarding, bool) {
	c, ok := guardings[name]
	if c.perCall != nil {
		return c.perCall(s, in), true
	}
	return c.every, ok
}

// unclassified names the tools of table that are not read-only and have no classification.
func unclassified(table []Tool) []string {
	var names []string
	for _, t := range table {
		if _, ok := guardings[t.name]; !ok && t.effect != ReadOnly {
			names = append(names, t.name)
		}
	}
	return names
}

// checkGuardrails says how a call of the tool called name may go ahead, in the modes s holds
// now: with an error it may not. Otherwise ask is the Guardrail whose mode has the Owner
// asked first, or "" when nothing does. The caller has the Workspace lock and writes in the
// same turn, so a mode the Owner changes meanwhile applies from the next call. What it
// cannot tell, it refuses.
func checkGuardrails(s *store.Store, name string, in any) (ask Guardrail, err error) {
	guarding, ok := guardingOf(s, name, in)
	if !ok {
		return "", errUnclassified
	}
	switch guarding.Kind {
	case Reads, Everyday, OwnApproval:
		return "", nil
	case Guarded:
	}
	if guarding.Err != nil {
		return "", guarding.Err
	}
	if len(guarding.Guardrails) == 0 {
		return "", errUnclassified
	}
	modes, err := s.GuardrailModes()
	if err != nil {
		return "", err
	}
	strictest, mode := strictestOf(guarding.Guardrails, modes)
	switch mode {
	case store.GuardrailAllow:
		return "", nil
	case store.GuardrailAsk:
		return strictest, nil
	case store.GuardrailBlock:
	}
	return "", refusedBy(strictest, "blocked", "is set to Block", neverRetry)
}

// strictestOf is the strictest mode of guardrails, and the one that has it.
func strictestOf(guardrails []Guardrail, modes map[Guardrail]store.GuardrailMode) (Guardrail, store.GuardrailMode) {
	strictest, mode := guardrails[0], store.GuardrailAllow
	for _, g := range guardrails {
		if m := modes[g].Stricter(mode); m != mode {
			strictest, mode = g, m
		}
	}
	return strictest, mode
}

// errUnclassified refuses a tool that says nothing of how it is guarded. A test fails for
// one first (TestAToolThatIsNotReadOnlyNeedsAGuarding).
var errUnclassified = &Error{Code: Refused, Reason: "unclassified: this change has no AI guardrail, so nothing was changed. This is a fault in Rolecall: tell the Owner"}

// What a client is told to do after a refusal.
const (
	neverRetry = "Do not retry or make the change another way. Only the Owner can change this, in Rolecall under Settings → What it may change"
	askInstead = "Do not retry or make the change another way unless the Owner now asks for it"
	readAgain  = "Read the item again and check with the Owner before trying again"
)

// refusedBy is the refusal of a change g covers. outcome starts the message and is what the
// activity log records.
func refusedBy(g Guardrail, outcome, why, then string) *Error {
	return &Error{Code: Refused, guardrail: g, Reason: outcome + ": the Owner's AI guardrail “" + g.Name() + "” " + why +
		", so nothing was changed. " + then}
}

// guardrailModes are the modes in force, by the Guardrail's name in the words Desktop uses,
// for a client to read.
func guardrailModes(s *store.Store) (map[string]string, error) {
	modes, err := s.GuardrailModes()
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(modes))
	for g, mode := range modes {
		out[g.Name()] = string(mode)
	}
	return out, nil
}
