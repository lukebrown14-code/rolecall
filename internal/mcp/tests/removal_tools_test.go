package mcp_test

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

type formAnswersOut struct {
	Exists   bool           `json:"exists"`
	Revision string         `json:"revision"`
	Answers  map[string]any `json:"answers"`
}

type answerOut struct {
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"`
}

type documentOut struct {
	Version int64  `json:"version"`
	Warning string `json:"warning"`
}

type documentHistoryOut struct {
	Versions []struct {
		ID             int64  `json:"id"`
		Actor          string `json:"actor"`
		Current        bool   `json:"current"`
		AttachmentName string `json:"attachment_name"`
	} `json:"versions"`
	Files []string `json:"files"`
}

// current is the version marked current, or 0.
func (h documentHistoryOut) current() int64 {
	for _, v := range h.Versions {
		if v.Current {
			return v.ID
		}
	}
	return 0
}

const (
	writtenID = "SWE/docs-written"
	readyID   = "SWE/docs-ready"
)

func readAnswers(t *testing.T, session *sdk.ClientSession) formAnswersOut {
	t.Helper()
	return decode[formAnswersOut](t, callTool(t, session, "read_form_answers", map[string]any{}))
}

// setAnswer sets key at the current revision, as the Owner asked.
func setAnswer(t *testing.T, session *sdk.ClientSession, key, value string) answerOut {
	t.Helper()
	return decode[answerOut](t, callTool(t, session, "set_form_answer", map[string]any{
		"key": key, "value": value, "revision": readAnswers(t, session).Revision, "confirmed": true,
	}))
}

func formValue(out formAnswersOut, section, key string) any {
	values, _ := out.Answers[section].(map[string]any)
	return values[key]
}

func documentVersions(t *testing.T, session *sdk.ClientSession, id, file string) documentHistoryOut {
	t.Helper()
	return decode[documentHistoryOut](t, callTool(t, session, "document_history", map[string]any{"id": id, "file": file}))
}

func refusedWith(t *testing.T, session *sdk.ClientSession, tool string, args map[string]any, code mcp.Code) {
	t.Helper()
	if got := failureOf(t, callTool(t, session, tool, args)); got.Code != code {
		t.Errorf("%s %v = %+v, want %s", tool, args, got, code)
	}
}

// Every section of the form answers can be set and removed, consents, declarations and
// diversity included, and removing one answer keeps the others.
func TestSetAndRemoveFormAnswersInEverySection(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	answers := map[string]string{
		"identity.pronouns": "they/them", "address.city": "Brisbane", "phone.compact": "+61400000000",
		"links.website": "example.test", "work_rights.notice": "Two weeks", "declarations.default": "No",
		"consents.marketing_opt_ins": "decline", "diversity.veteran": "Prefer not to say", "questions.drivers_licence": "Yes",
	}
	for key, value := range answers {
		if got := setAnswer(t, session, key, value); !got.Changed || got.Revision == "" {
			t.Errorf("set %s = %+v", key, got)
		}
	}
	setAnswer(t, session, "flexible_work", "Hybrid")
	read := readAnswers(t, session)
	for key, value := range answers {
		section, field, _ := strings.Cut(key, ".")
		if got := formValue(read, section, field); got != value {
			t.Errorf("%s = %v, want %s", key, got, value)
		}
	}
	for key := range answers {
		current := readAnswers(t, session)
		got := decode[answerOut](t, callTool(t, session, "remove_form_answer", map[string]any{"key": key, "revision": current.Revision, "confirmed": true}))
		if !got.Changed {
			t.Errorf("remove %s = %+v", key, got)
		}
		section, field, _ := strings.Cut(key, ".")
		after := readAnswers(t, session)
		if formValue(after, section, field) != nil || after.Answers["flexible_work"] != "Hybrid" {
			t.Errorf("after removing %s: %v", key, after.Answers)
		}
	}
	history, err := s.ProfileHistory("answers")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) == 0 || history[0].Actor != "Harness" {
		t.Errorf("newest version = %+v, want the Harness's", history)
	}
}

// Removing one answer changes only its line, and restore_profile_version brings it back;
// a restore that changes a consent needs the Owner's instruction too.
func TestRestoreARemovedFormAnswer(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	setAnswer(t, session, "work_rights.notice", "ZEBRA-NOTICE")
	setAnswer(t, session, "consents.privacy_statement", "accept")
	before := readAnswers(t, session)
	decode[answerOut](t, callTool(t, session, "remove_form_answer", map[string]any{"key": "consents.privacy_statement", "revision": before.Revision, "confirmed": true}))
	history := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "form-answers.yml"}))
	restore := map[string]any{"file": "form-answers.yml", "was": history.Versions[0].Version, "version": history.Versions[1].Version}
	refusedWith(t, session, "restore_profile_version", restore, mcp.Refused)
	restore["confirmed"] = true
	decode[profileChangeOut](t, callTool(t, session, "restore_profile_version", restore))
	if after := readAnswers(t, session); after.Revision != before.Revision {
		t.Errorf("restored answers = %v, want %v", after.Answers, before.Answers)
	}
	refusedWith(t, session, "restore_profile_version", restore, mcp.Refused) // was is stale now
	if record := toolRecord(t, s.Root(), "remove_form_answer"); strings.Contains(fmt.Sprint(record), "accept") {
		t.Errorf("activity record holds the answer: %v", record)
	}
}

func TestFormAnswerRefusals(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	first := setAnswer(t, session, "work_rights.notice", "Two weeks")
	setAnswer(t, session, "address.city", "Brisbane")
	now := readAnswers(t, session)
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		code mcp.Code
	}{
		"stale set":           {"set_form_answer", map[string]any{"key": "address.city", "value": "Perth", "revision": first.Revision}, mcp.Refused},
		"stale remove":        {"remove_form_answer", map[string]any{"key": "address.city", "revision": first.Revision}, mcp.Refused},
		"consent unconfirmed": {"set_form_answer", map[string]any{"key": "consents.privacy_statement", "value": "accept", "revision": now.Revision}, mcp.Refused},
		"declaration":         {"set_form_answer", map[string]any{"key": "declarations.default", "value": "No", "revision": now.Revision}, mcp.Refused},
		"diversity removal":   {"remove_form_answer", map[string]any{"key": "diversity.veteran", "revision": now.Revision}, mcp.Refused},
		"bad consent":         {"set_form_answer", map[string]any{"key": "consents.privacy_statement", "value": "yes", "revision": now.Revision, "confirmed": true}, mcp.Invalid},
		"unknown key":         {"set_form_answer", map[string]any{"key": "identity.nickname", "value": "A", "revision": now.Revision}, mcp.Invalid},
		"schema":              {"remove_form_answer", map[string]any{"key": "schema", "revision": now.Revision}, mcp.Invalid},
		"two lines":           {"set_form_answer", map[string]any{"key": "address.city", "value": "A\nB", "revision": now.Revision}, mcp.Invalid},
		"nothing to remove":   {"remove_form_answer", map[string]any{"key": "address.street", "revision": now.Revision}, mcp.NotFound},
	} {
		if got := failureOf(t, callTool(t, session, tc.tool, tc.args)); got.Code != tc.code {
			t.Errorf("%s: %s = %+v, want %s", name, tc.tool, got, tc.code)
		}
	}
	if after := readAnswers(t, session); after.Revision != now.Revision {
		t.Error("a refused call changed the answers")
	}
}

func TestDeleteAndRestoreADocument(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	path := filepath.Join(s.Root(), "jobs", writtenID, "resume.md")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	was := documentVersions(t, session, writtenID, "resume").current()
	refusedWith(t, session, "delete_document", map[string]any{"id": writtenID, "file": "resume", "was": was + 100}, mcp.Refused)
	for _, file := range []string{"jd", "notes", "fit", "attached-resume", "../../profile/master-profile.md"} {
		refusedWith(t, session, "delete_document", map[string]any{"id": writtenID, "file": file, "was": was}, mcp.Refused)
	}
	refusedWith(t, session, "delete_document", map[string]any{"id": writtenID, "file": "out/../jd.md", "was": was}, mcp.Invalid)
	refusedWith(t, session, "delete_document", map[string]any{"id": writtenID, "file": "prep", "was": 0}, mcp.NotFound)

	deleted := decode[documentOut](t, callTool(t, session, "delete_document", map[string]any{"id": writtenID, "file": "resume", "was": was}))
	if _, err := os.Stat(path); !os.IsNotExist(err) || deleted.Version != was {
		t.Fatalf("resume.md is still there (%v), deleted %+v", err, deleted)
	}
	history := documentVersions(t, session, writtenID, "resume")
	if history.current() != 0 || !slices.Contains(history.Files, "resume") {
		t.Errorf("history after deleting = %+v", history)
	}
	refusedWith(t, session, "restore_document_version", map[string]any{"id": writtenID, "file": "resume", "version": was, "was": was}, mcp.Refused)
	refusedWith(t, session, "restore_document_version", map[string]any{"id": writtenID, "file": "resume", "version": was + 100, "was": 0}, mcp.NotFound)
	decode[documentOut](t, callTool(t, session, "restore_document_version", map[string]any{"id": writtenID, "file": "resume", "version": was, "was": 0}))
	if got, err := os.ReadFile(path); err != nil || string(got) != string(original) {
		t.Errorf("restored = %q, %v", got, err)
	}
	if after := documentVersions(t, session, writtenID, "resume"); after.Versions[0].Actor != "Harness" {
		t.Errorf("newest version = %+v, want the Harness's", after.Versions[0])
	}
}

// A built PDF is deleted by its listed name, and comes back byte for byte, a later write
// of the Document notwithstanding.
func TestDeleteAndRestoreABuiltPDF(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	const file = "out/Owner Resume Role.pdf"
	path := filepath.Join(s.Root(), "jobs", readyID, filepath.FromSlash(file))
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	warned := decode[documentOut](t, callTool(t, session, "delete_document", map[string]any{
		"id": readyID, "file": "resume", "was": documentVersions(t, session, readyID, "resume").current(),
	}))
	if !strings.Contains(warned.Warning, file) {
		t.Errorf("warning = %q, want the PDF left behind", warned.Warning)
	}
	was := documentVersions(t, session, readyID, file).current()
	decode[documentOut](t, callTool(t, session, "delete_document", map[string]any{"id": readyID, "file": file, "was": was}))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the PDF is still there: %v", err)
	}
	decode[documentOut](t, callTool(t, session, "restore_document_version", map[string]any{"id": readyID, "file": file, "version": was, "was": 0}))
	if got, err := os.ReadFile(path); err != nil || string(got) != string(original) {
		t.Errorf("restored PDF differs: %v", err)
	}
}

func TestAttachReplaceRemoveAndRestoreAFile(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	dir := filepath.Join(s.Root(), "jobs", writtenID, "attached", "resume")
	attach := func(name, text string, was int64) documentOut {
		t.Helper()
		return decode[documentOut](t, callTool(t, session, "attach_file", map[string]any{
			"id": writtenID, "document": "resume", "name": name, "was": was,
			"content_base64": base64.StdEncoding.EncodeToString([]byte(text)),
		}))
	}
	holds := func(name, text string) {
		t.Helper()
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != text {
			t.Errorf("%s = %q, %v, want %q", name, got, err, text)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
			t.Errorf("attached folder = %v, %v", entries, err)
		}
	}
	first := attach("Mine.txt", "one", 0)
	second := attach("Newer.txt", "two", first.Version)
	holds("Newer.txt", "two")
	encoded := base64.StdEncoding.EncodeToString([]byte("three"))
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		code mcp.Code
	}{
		"stale attach": {"attach_file", map[string]any{"id": writtenID, "document": "resume", "name": "x.txt", "content_base64": encoded, "was": first.Version}, mcp.Refused},
		"stale remove": {"remove_attached_file", map[string]any{"id": writtenID, "document": "resume", "was": first.Version}, mcp.Refused},
		"a path":       {"attach_file", map[string]any{"id": writtenID, "document": "resume", "name": "../x.txt", "content_base64": encoded, "was": second.Version}, mcp.Invalid},
		"a type":       {"attach_file", map[string]any{"id": writtenID, "document": "resume", "name": "x.sh", "content_base64": encoded, "was": second.Version}, mcp.Invalid},
		"not base64":   {"attach_file", map[string]any{"id": writtenID, "document": "resume", "name": "x.txt", "content_base64": "%%%", "was": second.Version}, mcp.Invalid},
		"too large":    {"attach_file", map[string]any{"id": writtenID, "document": "resume", "name": "x.txt", "content_base64": strings.Repeat("A", 15<<20), "was": second.Version}, mcp.Invalid},
		"the CV":       {"remove_attached_file", map[string]any{"id": writtenID, "document": "cv", "was": 0}, mcp.Invalid},
		"nothing":      {"remove_attached_file", map[string]any{"id": writtenID, "document": "cover-letter", "was": 0}, mcp.NotFound},
	} {
		if got := failureOf(t, callTool(t, session, tc.tool, tc.args)); got.Code != tc.code {
			t.Errorf("%s: %s = %+v, want %s", name, tc.tool, got, tc.code)
		}
	}
	holds("Newer.txt", "two")

	decode[documentOut](t, callTool(t, session, "remove_attached_file", map[string]any{"id": writtenID, "document": "resume", "was": second.Version}))
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("attached folder after removing = %v, %v", entries, err)
	}
	history := documentVersions(t, session, writtenID, "attached-resume")
	if history.current() != 0 || history.Versions[0].AttachmentName != "Newer.txt" || history.Versions[0].Actor != "Harness" {
		t.Errorf("history = %+v", history)
	}
	restored := decode[documentOut](t, callTool(t, session, "restore_document_version", map[string]any{"id": writtenID, "file": "attached-resume", "version": second.Version, "was": 0}))
	holds("Newer.txt", "two")
	decode[documentOut](t, callTool(t, session, "restore_document_version", map[string]any{"id": writtenID, "file": "attached-resume", "version": first.Version, "was": restored.Version}))
	holds("Mine.txt", "one")
}

// A version whose copy is damaged cannot be restored over, deleted or removed.
func TestADamagedCopyRefusesTheRemoval(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	was := documentVersions(t, session, writtenID, "resume").current()
	copies, err := filepath.Glob(filepath.Join(s.Root(), ".versions", "*", "*"))
	if err != nil || len(copies) == 0 {
		t.Fatal(copies, err)
	}
	for _, file := range copies {
		if err := os.WriteFile(file, []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if result := callTool(t, session, "delete_document", map[string]any{"id": writtenID, "file": "resume", "was": was}); !result.IsError {
		t.Error("deleted a Document whose copy is damaged")
	}
	if _, err := os.Stat(filepath.Join(s.Root(), "jobs", writtenID, "resume.md")); err != nil {
		t.Error(err)
	}
}

// A link where an attached folder or a Document belongs is refused, so nothing outside the
// Workspace is removed.
func TestRemovingThroughALinkIsRefused(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	outside := filepath.Join(t.TempDir(), "keep.md")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(s.Root(), "jobs", writtenID)
	if err := os.Symlink(outside, filepath.Join(folder, "prep.md")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(folder, "attached")); err != nil {
		t.Skip(err)
	}
	for tool, args := range map[string]map[string]any{
		"delete_document":      {"id": writtenID, "file": "prep", "was": 0},
		"remove_attached_file": {"id": writtenID, "document": "resume", "was": 0},
	} {
		if result := callTool(t, session, tool, args); !result.IsError {
			t.Errorf("%s through a link succeeded", tool)
		}
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "keep" {
		t.Errorf("the file outside the Workspace = %q, %v", got, err)
	}
}

// Every tool that removes or replaces is marked destructive, so the client asks first.
func TestRemovalToolAnnotations(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, destructive := range map[string]bool{
		"read_form_answers": false, "set_form_answer": true, "remove_form_answer": true,
		"delete_document": true, "restore_document_version": true, "attach_file": true, "remove_attached_file": true,
	} {
		i := slices.IndexFunc(listed.Tools, func(tool *sdk.Tool) bool { return tool.Name == name })
		if i < 0 {
			t.Errorf("%s is not listed", name)
			continue
		}
		a := listed.Tools[i].Annotations
		if destructive && (a.ReadOnlyHint || a.DestructiveHint == nil || !*a.DestructiveHint) || !destructive && !a.ReadOnlyHint {
			t.Errorf("%s annotations = %+v, want destructive %v", name, a, destructive)
		}
	}
}
