package mcp

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// servedTools is every tool `rolecall mcp` can serve from a migrated Workspace.
func servedTools(t *testing.T) (*store.Store, []Tool) {
	t.Helper()
	s, err := store.OpenWorkspace(testenv.SQLiteFixture(t, "../../fixtures/workspace"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	tools := slices.Concat(Tools(s, func() int { return 14 }), SweepTools(s, ""), BuildTools(s, ""))
	return s, tools
}

// guardedTools is #492's table "What each Guardrail covers", written out by hand, one
// tool to its Guardrail.
var guardedTools = map[string]Guardrail{
	"replace_profile_file": GuardrailProfile, "replace_profile_section": GuardrailProfile, "capture_evidence": GuardrailProfile,
	"correct_evidence": GuardrailProfile, "retire_evidence": GuardrailProfile,
	"capture_form_answer": GuardrailFormAnswers, "correct_form_answer": GuardrailFormAnswers,
	"set_form_answer": GuardrailFormAnswers, "remove_form_answer": GuardrailFormAnswers,
	"update_application": GuardrailApplications, "edit_application": GuardrailApplications, "set_interest": GuardrailApplications,
	"edit_notes": GuardrailApplications, "move_application": GuardrailApplications, "apply_rules": GuardrailApplications,
	"save_application_event": GuardrailApplications, "restore_application_version": GuardrailApplications,
	"delete_document": GuardrailDocuments, "restore_document_version": GuardrailDocuments, "attach_file": GuardrailDocuments,
	"remove_attached_file": GuardrailDocuments, "delete_cv": GuardrailDocuments, "attach_general_cv_file": GuardrailDocuments,
	"remove_general_cv_file": GuardrailDocuments,
	"create_track":           GuardrailTracks, "rename_track": GuardrailTracks, "reorder_tracks": GuardrailTracks,
	"set_track_paused": GuardrailTracks, "delete_track": GuardrailTracks, "save_target_role": GuardrailTracks,
	"delete_target_role": GuardrailTracks, "save_track_positioning": GuardrailTracks, "apply_track_suggestion": GuardrailTracks,
	"save_search_preferences": GuardrailSettings, "update_settings": GuardrailSettings, "restore_setting": GuardrailSettings,
	"edit_source":         GuardrailSettings,
	"set_template_preset": GuardrailSettings,
}

var everydayTools = []string{"capture_lead", "discover_lead", "import_applications", "update_jd", "set_fit", "set_role_assessment",
	"write_document", "write_cv", "build_documents", "build_cv", "run_sweep", "check_listings", "fetch_ad", "record_manual_search",
	"save_interview_preparation", "save_form_record", "record_feedback"}

func TestEachWritingToolHasTheGuardingIssue492Gives(t *testing.T) {
	s, _ := servedTools(t)
	for name, guardrail := range guardedTools {
		got, ok := guardingOf(s, name, nil)
		if !ok || got.Kind != Guarded || !slices.Equal(got.Guardrails, []Guardrail{guardrail}) {
			t.Errorf("%s = %+v, %v; want guarded by %s", name, got, ok, guardrail)
		}
	}
	for _, name := range everydayTools {
		if got, ok := guardingOf(s, name, nil); !ok || got.Kind != Everyday || len(got.Guardrails) != 0 {
			t.Errorf("%s = %+v, %v; want everyday work", name, got, ok)
		}
	}
	if got, ok := guardingOf(s, "browser_submission", nil); !ok || got.Kind != OwnApproval {
		t.Errorf("browser_submission = %+v, %v; want its own approval", got, ok)
	}
}

func TestAToolThatIsNotReadOnlyNeedsAGuarding(t *testing.T) {
	_, tools := servedTools(t)
	if missing := unclassified(tools); len(missing) > 0 {
		t.Errorf("tools with no Guardrail, everyday-work or own-approval classification: %s", strings.Join(missing, ", "))
	}
	mystery := NewTool("mystery_writer", "A new writing tool.", Additive, func(_ context.Context, _ struct{}) (struct{}, error) { return struct{}{}, nil })
	reader := NewTool("mystery_reader", "A new reading tool.", ReadOnly, func(_ context.Context, _ struct{}) (struct{}, error) { return struct{}{}, nil })
	if got := unclassified([]Tool{mystery, reader}); !slices.Equal(got, []string{"mystery_writer"}) {
		t.Errorf("unclassified = %v, want only mystery_writer", got)
	}
}

func TestOnboardingStatusIsARead(t *testing.T) {
	s, _ := servedTools(t)
	for action, want := range map[string]GuardKind{"status": Reads, "import": Guarded, "confirm": Guarded, "answer": Guarded, "skip": Guarded, "discard": Guarded} {
		got, ok := guardingOf(s, "profile_onboarding", onboardingInput{Action: action})
		if !ok || got.Kind != want {
			t.Errorf("profile_onboarding %s = %+v, %v; want kind %d", action, got, ok, want)
		}
		if want == Guarded && !slices.Equal(got.Guardrails, []Guardrail{GuardrailProfile}) {
			t.Errorf("profile_onboarding %s guardrails = %v, want Profile", action, got.Guardrails)
		}
	}
}

func TestRestoreProfileVersionTakesTheGuardrailOfWhatItRestores(t *testing.T) {
	s, _ := servedTools(t)
	for file, want := range map[string]Guardrail{
		"form-answers.yml": GuardrailFormAnswers,
		"":                 GuardrailProfile, // a professional fact
		"profile.md":       GuardrailProfile,
	} {
		got, ok := guardingOf(s, "restore_profile_version", restoreProfileInput{File: file})
		if !ok || got.Kind != Guarded || !slices.Equal(got.Guardrails, []Guardrail{want}) {
			t.Errorf("restore_profile_version %q = %+v, %v; want %s", file, got, ok, want)
		}
	}
}

func TestRestoreDeletedItemTakesTheGuardrailOfWhatItRestores(t *testing.T) {
	s, _ := servedTools(t)
	if _, err := s.WriteCV("general", []byte("# CV\n"), false); err != nil {
		t.Fatal(err)
	}
	cv, err := s.DeleteCV("general", store.RevisionOf([]byte("# CV\n")))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddTrack("Spare"); err != nil {
		t.Fatal(err)
	}
	revision, err := s.TrackRevision("Spare")
	if err != nil {
		t.Fatal(err)
	}
	track, err := s.DeleteTrack("Spare", revision)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		id   int64
		want []Guardrail
	}{
		"a CV":              {cv, []Guardrail{GuardrailDocuments}},
		"a Track":           {track, []Guardrail{GuardrailTracks}},
		"an item not there": {9999, nil},
	} {
		got, ok := guardingOf(s, "restore_deleted_item", restoreDeletedInput{DeletedItem: c.id})
		if !ok || got.Kind != Guarded || !slices.Equal(got.Guardrails, c.want) {
			t.Errorf("restore_deleted_item of %s = %+v, %v; want %v", name, got, ok, c.want)
		}
	}
}

// What the check cannot read, it refuses, though every Guardrail was at Allow.
func TestTheCheckRefusesWhatItCannotRead(t *testing.T) {
	s, _ := servedTools(t)
	if ask, err := checkGuardrails(s, "create_track", nil); err != nil || ask != "" {
		t.Fatalf("create_track at Allow = %q, %v", ask, err)
	}
	if _, err := checkGuardrails(s, "mystery_writer", nil); err == nil {
		t.Error("a tool with no classification went ahead")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]any{
		"restore_deleted_item": restoreDeletedInput{DeletedItem: 1}, "create_track": nil,
		"profile_onboarding": onboardingInput{Action: "answer"},
	} {
		if _, err := checkGuardrails(s, name, in); err == nil {
			t.Errorf("%s went ahead on a Workspace that cannot be read", name)
		}
	}
}

// When it cannot be told whether the Workspace has a Profile, onboarding is held to the
// Profile Guardrail.
func TestOnboardingIsGuardedWhenTheProfileCannotBeRead(t *testing.T) {
	s, _ := servedTools(t)
	db, err := sql.Open("sqlite", filepath.Join(s.Root(), "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("ALTER TABLE profile_records RENAME TO damaged_records")
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGuardrailModes(map[Guardrail]store.GuardrailMode{GuardrailProfile: store.GuardrailBlock}); err != nil {
		t.Fatal(err)
	}
	if _, err := checkGuardrails(s, toolOnboarding, onboardingInput{Action: "import"}); err == nil || !strings.HasPrefix(err.Error(), "blocked: ") {
		t.Errorf("import = %v, want blocked", err)
	}
}
