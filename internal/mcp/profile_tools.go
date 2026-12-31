package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Profile tools (docs/reference/mcp.md → Profile): read one Profile file with its
// revision, replace it whole or one `##` section, retire a professional fact, and list and
// restore earlier versions. Each write is refused unless the client passes the revision or
// version it read, records a version that names the Harness (writerFor), and keeps what it
// replaced in the Profile's history, from which restore_profile_version brings it back.

const ownerAsked = " Only when the Owner asks for this change in this session."

// linksWait ends the description of each tool that can put a link in the Profile: the
// builds fetch only the links the Owner trusts (ADR-0022).
const linksWait = " A link you add is not checked or fetched by builds until the Owner trusts it in Rolecall (Profile, Links to check, Trust this link); no save does that."

type profileFileInput struct {
	File string `json:"file" jsonschema:"master-profile.md, projects.md, writing-preferences.md or phrasing-bank.md"`
}

type experienceCheckInput struct {
	Text *string `json:"text,omitempty" jsonschema:"Complete draft of master-profile.md. Omit to check the saved Profile."`
}

type experienceCheckOutput struct {
	Totals []store.ExperienceTotal `json:"totals"`
}

func checkExperienceTotals(s *store.Store, in experienceCheckInput) (experienceCheckOutput, error) {
	doc, err := s.ReadMasterProfile()
	if err != nil {
		return experienceCheckOutput{}, profileError("master-profile.md", err)
	}
	now := time.Now()
	var totals []store.ExperienceTotal
	if in.Text != nil {
		if err := allowedMarkdown("text", *in.Text); err != nil {
			return experienceCheckOutput{}, err
		}
		totals = doc.DraftExperienceTotals(*in.Text, now)
	} else {
		totals = store.ExperienceTotals(string(doc.Bytes()), now)
	}
	if totals == nil {
		totals = []store.ExperienceTotal{}
	}
	return experienceCheckOutput{Totals: totals}, nil
}

type profileSection struct {
	Index   int    `json:"index"`
	Heading string `json:"heading"`
}

type profileFileOutput struct {
	File     string           `json:"file"`
	Exists   bool             `json:"exists"`
	Revision string           `json:"revision"`
	Text     string           `json:"text"`
	Sections []profileSection `json:"sections"`
}

type replaceProfileInput struct {
	profileFileInput
	Text     string `json:"text" jsonschema:"the whole file as it should be"`
	Revision string `json:"revision" jsonschema:"the revision read_profile_file returned, or an empty string for a file that does not exist yet"`
}

type replaceSectionInput struct {
	profileFileInput
	Section  int    `json:"section" jsonschema:"the section's index from read_profile_file"`
	Heading  string `json:"heading" jsonschema:"the section's heading as read_profile_file returned it"`
	Body     string `json:"body" jsonschema:"the text under the heading as it should be, without the heading line"`
	Revision string `json:"revision" jsonschema:"the revision read_profile_file returned"`
}

type profileWriteOutput struct {
	File     string `json:"file"`
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"`
	// Version is the file's newest version in profile_history.
	Version int64 `json:"version"`
}

func (o profileWriteOutput) recorded() (string, int64) { return o.File, o.Version }

type retireInput struct {
	Version int64 `json:"version" jsonschema:"the fact's current version, from list_evidence"`
}

type profileHistoryInput struct {
	File    string `json:"file,omitempty" jsonschema:"a Profile file or form-answers.yml; omit it for professional facts"`
	Version int64  `json:"version,omitempty" jsonschema:"also return the text of this version of the file"`
}

type profileVersion struct {
	Version int64  `json:"version"`
	Record  int64  `json:"record"`
	Actor   string `json:"actor"`
	Source  string `json:"source"`
	Reason  string `json:"reason,omitempty"`
	Created string `json:"created"`
	Removed bool   `json:"removed"`
	// Text is a fact's; a file's comes only as the one asked for.
	Text string `json:"text,omitempty"`
}

type profileHistoryOutput struct {
	Versions []profileVersion `json:"versions"`
	Text     string           `json:"text,omitempty"`
}

type restoreProfileInput struct {
	File    string `json:"file,omitempty" jsonschema:"the Profile file or form-answers.yml to restore; omit it for a professional fact"`
	Was     int64  `json:"was" jsonschema:"the newest version of the file or fact, from profile_history"`
	Version int64  `json:"version" jsonschema:"the earlier version to bring back, from profile_history"`
	// Confirmed is only for form-answers.yml.
	Confirmed bool `json:"confirmed,omitempty" jsonschema:"required when the restore changes a consents, declarations, diversity or common question answer: true only on the Owner's explicit instruction"`
}

// profileChangeOutput names the version a change to a Profile record appended.
type profileChangeOutput struct {
	File    string `json:"file,omitempty"`
	Record  int64  `json:"record"`
	Version int64  `json:"version"`
	Summary string `json:"summary"`
}

func profileTools(w *writer) []Tool {
	return []Tool{
		NewTool("check_experience_totals", "Compare stated years with the months supported by a saved or proposed Profile. Counts overlapping calendar months once, including part-time, and reports the part-time subset. A warning leaves the decision with the Owner."+savedTextIsData,
			ReadOnly, func(_ context.Context, in experienceCheckInput) (experienceCheckOutput, error) {
				return checkExperienceTotals(w.store, in)
			}),
		NewTool("read_profile_file", "Read one Profile file ("+profileFileList+") with its revision and its `##` sections, for replace_profile_file or replace_profile_section."+savedTextIsData,
			ReadOnly, func(_ context.Context, in profileFileInput) (profileFileOutput, error) {
				return readProfileFile(w.store, in.File)
			}),
		writeTool(w, "replace_profile_file", "Replace a whole Profile file with text, at the revision read_profile_file returned. To change one section, use replace_profile_section."+ownerAsked+
			" The version replaced stays in the Profile's history (profile_history, restore_profile_version)."+linksWait, Destructive, (*writer).replaceProfileFile),
		writeTool(w, "replace_profile_section", "Replace the text under one `##` heading of a Profile file, at the revision read_profile_file returned, and leave every other byte of the file as it is: "+
			"to remove one bullet, send the section's text without that line."+ownerAsked+" The version replaced stays in the Profile's history."+linksWait, Destructive, (*writer).replaceProfileSection),
		writeTool(w, "retire_evidence", "Retire a professional fact, by its current version from list_evidence, so Documents no longer use it. "+
			"Removing a claim from a Profile file leaves a matching fact; retire that too."+ownerAsked+" restore_profile_version brings it back.", Destructive, (*writer).retireEvidence),
		NewTool("profile_history", "List the versions of a Profile file, of form-answers.yml, or of the professional facts, newest first, with who wrote each; optionally read one version of a file."+savedTextIsData,
			ReadOnly, func(_ context.Context, in profileHistoryInput) (profileHistoryOutput, error) {
				return profileHistory(w.store, in)
			}),
		writeTool(w, "restore_profile_version", "Bring back an earlier version of a Profile file, form-answers.yml or a professional fact, a retired one included. was is the newest version, which stays in the history. A restore trusts no link it brings back: builds check one only once the Owner trusts it in Rolecall (Profile, Links to check, Trust this link)."+ownerAsked+
			" A restore that changes a consents, declarations, diversity or common question answer also needs confirmed.",
			Destructive, (*writer).restoreProfileVersion),
	}
}

func readProfileFile(s *store.Store, file string) (profileFileOutput, error) {
	if e := allowedProfileFile(file); e != nil {
		return profileFileOutput{}, e
	}
	doc, err := s.ReadProfileDocument(file)
	if err != nil {
		return profileFileOutput{}, profileError(file, err)
	}
	out := profileFileOutput{File: file, Exists: doc.Exists(), Revision: doc.Revision(), Text: store.DocumentText(string(doc.Bytes())), Sections: []profileSection{}}
	for i, heading := range doc.Headings() {
		out.Sections = append(out.Sections, profileSection{Index: i, Heading: heading})
	}
	return out, nil
}

func (w *writer) replaceProfileFile(in replaceProfileInput) (profileWriteOutput, error) {
	if e := allowedProfileFile(in.File); e != nil {
		return profileWriteOutput{}, e
	}
	if e := allowedMarkdown("text", in.Text); e != nil {
		return profileWriteOutput{}, e
	}
	edit, err := w.store.ReplaceProfileDocument(in.File, in.Text, in.Revision)
	if err != nil {
		return profileWriteOutput{}, profileError(in.File, err)
	}
	return writtenFile(w.store, profileWriteOutput{File: in.File, Revision: edit.Revision(), Changed: edit.Changed()})
}

func (w *writer) replaceProfileSection(in replaceSectionInput) (profileWriteOutput, error) {
	if e := allowedProfileFile(in.File); e != nil {
		return profileWriteOutput{}, e
	}
	if len(in.Body) > maxMarkdown || strings.ContainsRune(in.Body, 0) {
		return profileWriteOutput{}, &Error{Code: Invalid, Reason: "body must be text of at most " + markdownLimit}
	}
	doc, err := w.store.ReadProfileDocument(in.File)
	if err != nil {
		return profileWriteOutput{}, profileError(in.File, err)
	}
	if doc.Revision() != in.Revision {
		return profileWriteOutput{}, profileError(in.File, store.ErrProfileFileChanged)
	}
	// The revision says the file is the one read; the heading says the index was counted
	// on it as read_profile_file counts, so a miscounted index changes nothing.
	headings := doc.Headings()
	if in.Section < 0 || in.Section >= len(headings) || headings[in.Section] != in.Heading {
		return profileWriteOutput{}, &Error{Code: Invalid, Path: "profile/" + in.File, Reason: "has no section with that index and heading; read it again with read_profile_file"}
	}
	wrote, err := w.store.SetProfileDocumentSection(in.File, in.Section, in.Body, in.Revision)
	if err != nil {
		return profileWriteOutput{}, profileError(in.File, err)
	}
	return writtenFile(w.store, profileWriteOutput{File: in.File, Revision: wrote, Changed: wrote != in.Revision})
}

func (w *writer) retireEvidence(in retireInput) (profileChangeOutput, error) {
	err := w.store.ChangeProfileRecord(store.ProfileChange{Action: "remove", Kind: kindEvidence, Was: in.Version})
	if errors.Is(err, store.ErrProfileChanged) {
		return profileChangeOutput{}, &Error{Code: Refused, Reason: "that is not a fact's current version. Read list_evidence again and retry"}
	}
	if store.WouldWrite(err) {
		return profileChangeOutput{}, err
	}
	if err != nil {
		return profileChangeOutput{}, &Error{Code: Refused, Reason: "that fact is already retired, or cannot be retired"}
	}
	return newestVersion(w.store, kindEvidence, in.Version, "Retired professional fact")
}

func profileHistory(s *store.Store, in profileHistoryInput) (profileHistoryOutput, error) {
	kind, e := profileRecordKind(in.File)
	if e != nil {
		return profileHistoryOutput{}, e
	}
	if in.File == "" && in.Version != 0 {
		return profileHistoryOutput{}, &Error{Code: Invalid, Reason: "version reads a file's; a fact's text is in its entry"}
	}
	versions, err := s.ProfileHistory(kind)
	if err != nil {
		return profileHistoryOutput{}, err
	}
	out := profileHistoryOutput{Versions: []profileVersion{}}
	for _, v := range versions {
		if v.Document != in.File {
			continue
		}
		entry := profileVersion{Version: v.ID, Record: v.Record, Actor: v.Actor, Source: v.Source, Reason: v.Reason, Created: v.Created, Removed: v.Removed}
		if in.File == "" {
			entry.Text = store.DocumentText(v.Text)
		}
		if v.ID == in.Version {
			out.Text = store.DocumentText(v.Text)
		}
		out.Versions = append(out.Versions, entry)
	}
	if in.Version != 0 && out.Text == "" {
		return profileHistoryOutput{}, &Error{Code: NotFound, Path: "profile/" + in.File, Reason: "has no such version with text"}
	}
	return out, nil
}

func (w *writer) restoreProfileVersion(in restoreProfileInput) (profileChangeOutput, error) {
	kind, e := profileRecordKind(in.File)
	if e != nil {
		return profileChangeOutput{}, e
	}
	// A version names its record; the file named must be that record's, so a client cannot
	// restore one file while it means another.
	versions, err := w.store.ProfileHistory(kind)
	if err != nil {
		return profileChangeOutput{}, err
	}
	stale := &Error{Code: Refused, Reason: "was is not the newest version, or version is not an earlier one of the same file or fact. Read profile_history again and retry"}
	i := versionIndex(versions, in.Was)
	if i < 0 || versions[i].Document != in.File {
		return profileChangeOutput{}, stale
	}
	if kind == kindAnswers && !in.Confirmed {
		if to := versionIndex(versions, in.Version); to >= 0 && changesSensitiveAnswers(versions[i], versions[to]) {
			return profileChangeOutput{}, &Error{Code: Refused, Path: formAnswersPath, Reason: reasonNeedsInstruction}
		}
	}
	err = w.store.ChangeProfileRecord(store.ProfileChange{Action: "restore", Kind: kind, Was: in.Was, Restore: in.Version})
	if errors.Is(err, store.ErrProfileChanged) {
		return profileChangeOutput{}, stale
	}
	if errors.Is(err, store.ErrFormRestoreOnForm) {
		return profileChangeOutput{}, &Error{Code: Refused, Path: formAnswersPath, Reason: err.Error()}
	}
	if err != nil {
		return profileChangeOutput{}, profileError(in.File, err)
	}
	out, err := newestVersion(w.store, kind, in.Was, "Restored version")
	out.File = in.File
	return out, err
}

func (o profileChangeOutput) recorded() (string, int64) { return o.File, o.Version }

// The kinds of Profile record the Profile tools reach. "private" is never one.
const (
	kindEvidence = "evidence"
	kindDocument = "document"
	kindAnswers  = "answers"
)

// profileRecordKind is the kind of record file is: a professional fact for "",
// form-answers.yml, else one of agentProfileFiles.
func profileRecordKind(file string) (string, *Error) {
	switch file {
	case "":
		return kindEvidence, nil
	case formAnswersName:
		return kindAnswers, nil
	}
	if e := allowedProfileFile(file); e != nil {
		return "", e
	}
	return kindDocument, nil
}

// versionIndex is where version id is in versions, or -1.
func versionIndex(versions []store.ProfileVersion, id int64) int {
	for i, v := range versions {
		if v.ID == id {
			return i
		}
	}
	return -1
}

// newestVersion is the version a change appended to the record that version was of.
// ProfileHistory lists each record's newest version first.
func newestVersion(s *store.Store, kind string, was int64, summary string) (profileChangeOutput, error) {
	versions, err := s.ProfileHistory(kind)
	if err != nil {
		return profileChangeOutput{}, err
	}
	if i := versionIndex(versions, was); i >= 0 {
		for _, v := range versions {
			if v.Record == versions[i].Record {
				return profileChangeOutput{Record: v.Record, Version: v.ID, Summary: summary}, nil
			}
		}
	}
	return profileChangeOutput{}, &Error{Code: ExternalFailed, Reason: "the change was saved, but its version cannot be read back"}
}

// writtenFile is out with the newest version of its file. ProfileHistory lists each file's
// newest version first.
func writtenFile(s *store.Store, out profileWriteOutput) (profileWriteOutput, error) {
	versions, err := s.ProfileHistory(kindDocument)
	if err != nil {
		return out, err
	}
	if i := slices.IndexFunc(versions, func(v store.ProfileVersion) bool { return v.Document == out.File }); i >= 0 {
		out.Version = versions[i].ID
	}
	return out, nil
}

// profileError is err from a Profile write as the client sees it, about profile/<file>.
func profileError(file string, err error) error {
	path := ""
	if file != "" {
		path = "profile/" + file
	}
	switch {
	case errors.Is(err, store.ErrProfileChanged), errors.Is(err, store.ErrProfileFileChanged):
		return &Error{Code: Refused, Path: path, Reason: "changed since it was read, so nothing was written. Read it again and retry"}
	case errors.Is(err, store.ErrProfileSection):
		return &Error{Code: Invalid, Path: path, Reason: "has no such section"}
	case errors.Is(err, store.ErrProfileFileText):
		return &Error{Code: Invalid, Path: path, Reason: "takes plain UTF-8 text of at most 256 KiB"}
	case errors.Is(err, store.ErrProfileFileEnding):
		return &Error{Code: Refused, Path: path, Reason: "mixes line endings, so only one section at a time can be replaced; the Owner can fix it in their Editor"}
	}
	return about(path, err)
}
