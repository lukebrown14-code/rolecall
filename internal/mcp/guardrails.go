package mcp

import (
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// How each tool that is not read-only is guarded (ADR-0024, docs/reference/mcp.md → Guardrails).
// A tool is covered by one of the six Guardrails, is everyday work, or has its own approval.
// This only classifies: the modes are not enforced yet, so no call changes.

// Guardrail is one of the six Guardrails the Owner sets a mode on.
type Guardrail string

const (
	GuardrailProfile      Guardrail = "Profile"
	GuardrailFormAnswers  Guardrail = "Form answers"
	GuardrailApplications Guardrail = "Applications"
	GuardrailDocuments    Guardrail = "Documents and files"
	GuardrailTracks       Guardrail = "Tracks"
	GuardrailSettings     Guardrail = "Search and settings"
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
// stricter mode. Guardrails is empty for any other kind, and for a Guarded call that names
// nothing to change, such as a restore of an item that does not exist: the tool refuses that
// itself.
type Guarding struct {
	Kind       GuardKind
	Guardrails []Guardrail
}

func covered(g ...Guardrail) guardFunc {
	return func(*store.Store, any) Guarding { return Guarding{Kind: Guarded, Guardrails: g} }
}

func kind(k GuardKind) guardFunc {
	return func(*store.Store, any) Guarding { return Guarding{Kind: k} }
}

// guardFunc works out how one call is guarded, from the Workspace as it is now and the
// call's input (the value the tool's In type holds). Most ignore both.
type guardFunc func(s *store.Store, in any) Guarding

// guardings is the classification of every tool that is not read-only, by name. A tool
// missing from it fails TestAToolThatIsNotReadOnlyNeedsAGuarding.
var guardings = map[string]guardFunc{}

func init() {
	for guardrail, names := range map[Guardrail][]string{
		GuardrailProfile:      {"replace_profile_file", "replace_profile_section", "capture_evidence", "correct_evidence", "retire_evidence"},
		GuardrailFormAnswers:  {"capture_form_answer", "correct_form_answer", "set_form_answer", "remove_form_answer"},
		GuardrailApplications: {"update_application", "edit_application", "set_interest", "edit_notes", "move_application", "apply_rules", "save_application_event", "restore_application_version"},
		GuardrailDocuments: {"delete_document", "restore_document_version", "attach_file", "remove_attached_file", "delete_cv",
			"attach_general_cv_file", "remove_general_cv_file"},
		GuardrailTracks: {"create_track", "rename_track", "reorder_tracks", "set_track_paused", "delete_track", "save_target_role",
			"delete_target_role", "save_track_positioning", "apply_track_suggestion"},
		GuardrailSettings: {"save_search_preferences", "update_settings", "restore_setting", "set_template_preset"},
	} {
		for _, name := range names {
			guardings[name] = covered(guardrail)
		}
	}
	for _, name := range []string{"capture_lead", "discover_lead", "import_applications", "update_jd", "set_fit", "set_role_assessment",
		"write_document", "write_cv", "build_documents", "build_cv", "run_sweep", "check_listings", "fetch_ad", "record_manual_search",
		"save_interview_preparation", "record_feedback",
		// document_history only records the versions of files it finds changed outside Rolecall.
		"document_history"} {
		guardings[name] = kind(Everyday)
	}
	guardings["browser_submission"] = kind(OwnApproval)

	// profile_onboarding's status action only reads. Its other actions fall under Profile
	// until the Workspace has one; the check that skips it then belongs to the enforcement.
	guardings["profile_onboarding"] = func(_ *store.Store, in any) Guarding {
		if call, ok := in.(onboardingInput); ok && call.Action == actionStatus {
			return Guarding{Kind: Reads}
		}
		return Guarding{Kind: Guarded, Guardrails: []Guardrail{GuardrailProfile}}
	}
	// A restore takes the Guardrail of what it restores.
	guardings["restore_profile_version"] = func(_ *store.Store, in any) Guarding {
		if call, ok := in.(restoreProfileInput); ok && call.File == formAnswersName {
			return Guarding{Kind: Guarded, Guardrails: []Guardrail{GuardrailFormAnswers}}
		}
		return Guarding{Kind: Guarded, Guardrails: []Guardrail{GuardrailProfile}}
	}
	guardings["restore_deleted_item"] = func(s *store.Store, in any) Guarding {
		call, _ := in.(restoreDeletedInput)
		items, err := s.DeletedItems()
		if err != nil {
			return Guarding{Kind: Guarded}
		}
		for _, item := range items {
			if item.ID != call.DeletedItem {
				continue
			}
			switch item.Kind {
			case store.DeletedCV, store.DeletedCVFile:
				return Guarding{Kind: Guarded, Guardrails: []Guardrail{GuardrailDocuments}}
			case store.DeletedTrack, store.DeletedRole:
				return Guarding{Kind: Guarded, Guardrails: []Guardrail{GuardrailTracks}}
			}
		}
		return Guarding{Kind: Guarded}
	}
}

// guardingOf is how calling the tool called name with in is guarded, read from s as it is
// now. It reports ok false for a tool that has no classification.
func guardingOf(s *store.Store, name string, in any) (Guarding, bool) {
	guard, ok := guardings[name]
	if !ok {
		return Guarding{}, false
	}
	return guard(s, in), true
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
