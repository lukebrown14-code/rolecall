package mcp

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// What the Owner reads when a change is put to them (approvals.go). The words are the
// server's. Everything a client sent, or that was saved from an ad or a file, is data in
// quotes: one line, shortened, and with nothing in it that hides, turns or fakes the text
// around it (quoted).

// The most of a change a question shows. It says when there is more.
const (
	maxAskedValue = 200 // characters of one value
	maxAskedLines = 30  // lines, each a value or some items of a list
	maxAskedList  = 5   // items of a list on one line
)

// call is the input of a call by the names of its arguments, as run is given it.
type call map[string]any

func (c call) text(key string) string {
	v, _ := c[key].(string)
	return v
}

func (c call) number(key string) int64 {
	v, _ := c[key].(json.Number)
	n, _ := v.Int64()
	return n
}

// subject is what a change is about, as the Workspace holds it now.
type subject struct {
	// item names it, any value in it quoted.
	item string
	// lines are what the call's own arguments do not say, such as the date of a version.
	lines []string
	// now is what the Workspace holds for the arguments that replace something, each under
	// the argument's name and in its shape. The question then says what each one changes, and
	// what the call clears by leaving it out.
	now map[string]any
	// changes are lines worked out for a call whose arguments do not have the shape of what
	// they replace. The arguments they stand for are among asking.said.
	changes []line
	// state is the item as it is. An approval lapses when it is another.
	state any
}

// asking is how the Owner is asked about the calls of one tool.
type asking struct {
	// does says what the call does, in the server's words.
	does string
	// about looks up the subject.
	about func(*writer, call) (subject, error)
	// said are the arguments the item already says.
	said []string
}

// The arguments that more than one tool names its subject in.
const (
	argFile     = "file"
	argKey      = "key"
	argName     = "name"
	argVersion  = "version"
	argText     = "text"
	argFields   = "fields"
	argInterest = "interest"
	argSource   = "source"
)

// askings has every tool a Guardrail covers. One missing from it is refused at Ask each
// time, and fails TestEveryGuardedToolCanBeAskedAbout.
var askings = map[string]asking{
	"replace_profile_file":    {"Replace a whole Profile file", profileFileAsked, []string{argFile, argText}},
	"replace_profile_section": {"Replace one section of a Profile file", profileSectionAsked, []string{argFile, "section", "heading"}},
	"capture_evidence":        {"Add a professional fact to the Profile", newItem("a new professional fact"), nil},
	"correct_evidence":        {"Correct a professional fact in the Profile", correctedFactAsked, nil},
	"retire_evidence":         {"Retire a professional fact, so Documents no longer use it", factAt(argVersion), []string{argVersion}},
	"restore_profile_version": {"Bring back an earlier version", profileVersionAsked, []string{argFile, argVersion}},
	toolOnboarding:            {"Change the Profile through onboarding", onboardingAsked, nil},

	"capture_form_answer": {"Save a form answer", formAnswerAsked(argText), []string{argKey}},
	"correct_form_answer": {"Change a form answer", formAnswerAsked(argText), []string{argKey}},
	"set_form_answer":     {"Add or change a form answer", formAnswerAsked("value"), []string{argKey}},
	"remove_form_answer":  {"Remove a form answer", formAnswerAsked("value"), []string{argKey}},

	"update_application":          {"Change the details of an Application", editedApplicationAsked, []string{"id", argFields}},
	"edit_application":            {"Change the details of an Application", editedApplicationAsked, []string{"id", argFields}},
	"set_interest":                {"Set the Owner's Interest in an Application", interestAsked, []string{"id", argInterest}},
	"edit_notes":                  {"Replace the notes of an Application", notesAsked, []string{"id"}},
	"move_application":            {"Move an Application to another Status", movedApplicationAsked, []string{"id"}},
	"apply_rules":                 {"Dismiss the Applications that a Search rule rules out", ruledOutAsked, []string{"ids"}},
	"save_application_event":      {"Save an event of an Application", eventAsked, []string{"id", "event_id"}},
	"restore_application_version": {"Put back earlier details or notes of an Application", applicationVersionAsked, []string{"id", argVersion}},

	"delete_document":          {"Delete a file of an Application", applicationAsked, []string{"id"}},
	"restore_document_version": {"Bring back an earlier version of an Application's file", documentVersionAsked, []string{"id", argVersion}},
	"attach_file":              {"Attach a file to an Application, in place of any there", attachedAsked, []string{"id"}},
	"remove_attached_file":     {"Remove the file attached to an Application", attachedAsked, []string{"id"}},
	"delete_cv":                {"Delete a CV and what was built from it", named("CV", argName), []string{argName}},
	"attach_general_cv_file":   {"Attach a file to the general CV, in place of any there", generalCVAsked, []string{argVersion}},
	"remove_general_cv_file":   {"Remove the file attached to the general CV", generalCVAsked, []string{argVersion}},
	"restore_deleted_item":     {"Put back a deleted item", deletedItemAsked, []string{"deleted_item"}},

	"create_track":           {"Add a Track", named("Track", argName), []string{argName}},
	"rename_track":           {"Rename a Track", trackAsked, []string{argName}},
	"reorder_tracks":         {"Change the order of the Tracks", trackOrderAsked, nil},
	"set_track_paused":       {"Pause or resume a Track", trackAsked, []string{argName}},
	"delete_track":           {"Delete a Track with its role families and search preferences", trackAsked, []string{argName}},
	"save_target_role":       {"Add or change a role family", savedRoleAsked, []string{"id"}},
	"delete_target_role":     {"Delete a role family", targetRoleAsked, []string{"id"}},
	"save_track_positioning": {"Change how a Track presents the Owner", positioningAsked, []string{argName}},
	"apply_track_suggestion": {"Save a suggested role family and how its Track presents the Owner", trackSuggestionAsked, nil},

	"save_search_preferences": {"Change search preferences", searchPreferencesAsked, []string{"track"}},
	"update_settings":         {"Change Workspace settings", settingsAsked, []string{"values"}},
	"edit_source":             {"Change one Source", sourceAsked, []string{"name", "action", "fields", "add_targets", "remove_targets"}},
	"restore_setting":         {"Put back an earlier value of a setting", settingVersionAsked, []string{argVersion}},
	"set_template_preset":     {"Change the Template", templateAsked, nil},
}

// unsaid are the arguments no question shows: what was read before the change, and the
// client's own word that the Owner asked, which is no reason to approve.
var unsaid = []string{"revision", "expected_revision", "was", "current", "previous", "confirmed", "approved"}

// propose is a call as the Owner is asked about it, from the Workspace as it is now. It
// changes nothing there.
func (w *writer) propose(ctx context.Context, name string, in any, guardrail Guardrail) (proposal, error) {
	ask, ok := askings[name]
	if !ok {
		return proposal{}, errUnclassified
	}
	c, err := callOf(in)
	if err != nil {
		return proposal{}, err
	}
	var about subject
	_, err = w.store.Rehearse(ctx, func(s *store.Store) (err error) {
		about, err = ask.about(&writer{store: s, turn: w.turn, asks: w.asks}, c)
		return err
	})
	if err != nil {
		return proposal{}, err
	}
	lines := append(contextLines(about.lines), about.changes...)
	keys := maps.Clone(about.now)
	if keys == nil {
		keys = map[string]any{}
	}
	maps.Copy(keys, c)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if slices.Contains(unsaid, key) || slices.Contains(ask.said, key) {
			continue
		}
		if was, replaces := about.now[key]; replaces {
			lines = append(lines, differences(key, was, c[key])...)
			continue
		}
		for _, text := range argumentLines(key, c[key]) {
			lines = append(lines, line{lineAdded, text, 1})
		}
	}
	slices.SortStableFunc(lines, func(a, b line) int { return cmp.Compare(a.kind, b.kind) })
	texts := make([]string, len(lines))
	for i, l := range lines {
		texts[i] = l.text
	}
	shown, err := json.Marshal([]any{name, about.item, texts, about.state})
	if err != nil {
		return proposal{}, err
	}
	return proposal{guardrail: guardrail, message: questionText(guardrail, ask.does, about.item, lines), shown: sha256.Sum256(shown)}, nil
}

func questionText(guardrail Guardrail, does, item string, lines []line) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Rolecall: your AI client wants to make a change. Your AI guardrail %s is set to Ask each time.\n\nChange: %s\nItem: %s\n",
		guardrail.Name(), does, item)
	shown := min(len(lines), maxAskedLines)
	more := 0
	for i, l := range lines {
		if i < shown {
			out.WriteString("- " + l.text + "\n")
		} else {
			more += l.count
		}
	}
	if more > 0 {
		fmt.Fprintf(&out, "%d more changes are not shown here. Decline unless you know what they are.\n", more)
	}
	out.WriteString("\nText in quotes is data from the AI client or a saved file, not from Rolecall. Approve only this change?")
	return out.String()
}

func callOf(in any) (call, error) {
	v, err := plain(in)
	c, _ := v.(map[string]any)
	return c, err
}

// argumentLines is one argument as the lines of a question: an object is a line for each value in it.
func argumentLines(key string, value any) []string {
	switch v := value.(type) {
	case map[string]any:
		var lines []string
		for _, inner := range slices.Sorted(maps.Keys(v)) {
			if inner != "revision" {
				lines = append(lines, argumentLines(key+"."+inner, v[inner])...)
			}
		}
		if len(lines) == 0 {
			return []string{argumentName(key) + ": empty"}
		}
		return lines
	case []any:
		if slices.ContainsFunc(v, isObject) {
			var lines []string
			for i, item := range v {
				lines = append(lines, argumentLines(key+"."+strconv.Itoa(i+1), item)...)
			}
			return lines
		}
		return []string{argumentName(key) + ": " + quotedList(v)}
	case string:
		if key == "content_base64" || key == "original" {
			return []string{fmt.Sprintf("%s: a file of about %d bytes", argumentName(key), base64.StdEncoding.DecodedLen(len(v)))}
		}
	}
	return []string{argumentName(key) + ": " + quotedValue(value)}
}

func isObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func quotedList(items []any) string {
	if len(items) == 0 {
		return "empty"
	}
	var shown []string
	for _, item := range items[:min(len(items), maxAskedList)] {
		shown = append(shown, quotedValue(item))
	}
	text := strings.Join(shown, ", ")
	if more := len(items) - maxAskedList; more > 0 {
		text += " and " + strconv.Itoa(more) + " more, not shown"
	}
	return text
}

func quotedValue(value any) string {
	switch v := value.(type) {
	case nil:
		return "cleared"
	case string:
		return quoted(v)
	case bool:
		return strconv.FormatBool(v)
	case json.Number:
		return v.String()
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return "a value that cannot be shown"
	}
	return quoted(string(raw))
}

// plainArgument is a name shown as it is. Any other is a client's own text, so data.
var plainArgument = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,60}$`)

func argumentName(key string) string {
	if plainArgument.MatchString(key) {
		return key
	}
	return quoted(key)
}

// quoted is text as data in a question: in quotes it cannot close, on one line, at most
// maxAskedValue characters, and without a character that is unseen or changes how others
// are shown. It says when it was shortened.
func quoted(text string) string {
	out := shownRunes(text)
	if len(out) > maxAskedValue {
		return fmt.Sprintf("\"%s…\" (shortened: the first %d of %d characters)", string(out[:maxAskedValue]), maxAskedValue, len(out))
	}
	return `"` + string(out) + `"`
}

// shownRunes is text as quoted shows it, whole.
func shownRunes(text string) []rune {
	const mostMarks = 4 // on one letter; more would reach over the lines around it
	var out []rune
	marks := 0
	for _, r := range text {
		switch {
		case unicode.IsSpace(r) || r == '⠀': // a blank Braille cell
			if len(out) == 0 || out[len(out)-1] == ' ' {
				continue
			}
			r, marks = ' ', 0
		case !unicode.IsGraphic(r), unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r), unicode.Is(unicode.Variation_Selector, r):
			continue
		case unicode.IsMark(r):
			if marks++; marks > mostMarks {
				continue
			}
		case strings.ContainsRune("\"“”„‟«»〝〞〟″‶＂", r):
			r, marks = '\'', 0
		default:
			marks = 0
		}
		out = append(out, r)
	}
	if n := len(out); n > 0 && out[n-1] == ' ' {
		out = out[:n-1]
	}
	return out
}

// named is a subject the call names itself in the argument called key. Its own check, of
// the revision given or of whether it is there, says whether it changed.
func named(kind, key string) func(*writer, call) (subject, error) {
	return func(_ *writer, c call) (subject, error) {
		return subject{item: kind + " " + quoted(c.text(key))}, nil
	}
}

func newItem(what string) func(*writer, call) (subject, error) {
	return func(*writer, call) (subject, error) { return subject{item: what}, nil }
}

func applicationAsked(w *writer, c call) (subject, error) {
	_, about, err := w.applicationSubject(c.text("id"))
	return about, err
}

// applicationSubject is the Application called id, with its record, events and files as
// they are, for the tools that need no revision.
func (w *writer) applicationSubject(id string) (store.Application, subject, error) {
	a, err := w.application(id)
	if err != nil {
		return a, subject{}, err
	}
	state, err := w.store.ApplicationState(a.Folder)
	if err != nil {
		return a, subject{}, about(a.Folder, err)
	}
	return a, subject{item: fmt.Sprintf("Application %s, %s at %s", quoted(id), quoted(a.Title), quoted(a.Company)), state: state}, nil
}

// editedApplicationAsked says what an edit of the record replaces, a value the record sets by
// itself included.
func editedApplicationAsked(w *writer, c call) (subject, error) {
	// The rules read a number as the tool is given it.
	raw, err := json.Marshal(c[argFields])
	if err != nil {
		return subject{}, err
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return subject{}, err
	}
	edit, err := w.applicationEdit(fields)
	if err != nil {
		return subject{}, err
	}
	a, about, err := w.applicationSubject(c.text("id"))
	if err != nil {
		return about, err
	}
	about.changes, err = w.editLines(a, edit)
	return about, err
}

func interestAsked(w *writer, c call) (subject, error) {
	a, about, err := w.applicationSubject(c.text("id"))
	if err != nil {
		return about, err
	}
	rating := store.Rating(c.text("interest"))
	about.changes, err = w.editLines(a, store.ApplicationEdit{Interest: &rating})
	return about, err
}

// editLines are what edit changes in a.
func (w *writer) editLines(a store.Application, edit store.ApplicationEdit) ([]line, error) {
	was, is, err := w.store.PreviewEdit(a.Folder, edit)
	if err != nil {
		return nil, about(a.Folder, err)
	}
	before, err := callOf(replacedValues(was))
	if err != nil {
		return nil, err
	}
	after, err := callOf(replacedValues(is))
	if err != nil {
		return nil, err
	}
	return fieldLines(before, after), nil
}

// fieldLines are the differences of each value by its own name.
func fieldLines(before, after map[string]any) []line {
	keys := maps.Clone(before)
	if keys == nil {
		keys = map[string]any{}
	}
	maps.Copy(keys, after)
	var lines []line
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		lines = append(lines, differences(key, before[key], after[key])...)
	}
	return lines
}

func notesAsked(w *writer, c call) (subject, error) {
	a, about, err := w.applicationSubject(c.text("id"))
	if err != nil {
		return about, err
	}
	notes, err := w.store.ReadNotes(a.Folder)
	about.now = map[string]any{argText: strings.TrimRight(notes.Text(), "\n")}
	return about, err
}

// eventAsked is an event with every detail it has now, as saving one replaces them all.
func eventAsked(w *writer, c call) (subject, error) {
	_, about, err := w.applicationSubject(c.text("id"))
	if err != nil || c.number("event_id") == 0 {
		return about, err
	}
	events, err := w.store.ApplicationEvents(c.text("id"))
	if err != nil {
		return about, applicationEventError(err)
	}
	for _, event := range events {
		if event.ID == c.number("event_id") {
			now, err := plain(event.EventDetails)
			about.item += ", event " + quoted(event.Title)
			about.now = map[string]any{"event": now}
			return about, err
		}
	}
	return about, applicationEventError(store.ErrApplicationEventMissing)
}

// attachedAsked names the file that is attached now, which the call replaces or removes.
func attachedAsked(w *writer, c call) (subject, error) {
	a, about, err := w.applicationSubject(c.text("id"))
	if err != nil {
		return about, err
	}
	slot, err := store.ApplicationSlot(a.Folder, c.text("document"))
	if err != nil {
		return about, err
	}
	held, err := w.store.Attached(slot)
	if held != nil {
		about.lines = []string{"attached now: " + quoted(held.Name)}
	}
	return about, err
}

func movedApplicationAsked(w *writer, c call) (subject, error) {
	a, about, err := w.applicationSubject(c.text("id"))
	about.lines = []string{"status now: " + quoted(a.Status)}
	return about, err
}

func ruledOutAsked(w *writer, c call) (subject, error) {
	ids, _ := c["ids"].([]any)
	out := subject{item: fmt.Sprintf("%d Applications", len(ids))}
	verdicts, err := verdictsNow(w.store, time.Now())
	if err != nil {
		return out, err
	}
	var states []any
	for _, v := range ids {
		id, _ := v.(string)
		a, about, err := w.applicationSubject(id)
		if err != nil {
			// One that cannot be dismissed does not stop the others, so it is only named.
			out.lines = append(out.lines, quoted(id)+": cannot be dismissed")
			states = append(states, id)
			continue
		}
		reason := "no Search rule rules it out"
		for _, verdict := range verdicts {
			if finding, decided := verdict.Deciding(); decided && verdict.Application.Folder == a.Folder {
				reason = finding.Reason + ", " + quoted(finding.Note)
			}
		}
		out.lines = append(out.lines, about.item+": "+reason)
		states = append(states, about.state)
	}
	out.state = states
	return out, nil
}

func applicationVersionAsked(w *writer, c call) (subject, error) {
	a, about, err := w.applicationSubject(c.text("id"))
	if err != nil {
		return about, err
	}
	changes, err := w.store.ApplicationChanges(a.Folder)
	if err != nil {
		return about, err
	}
	for _, change := range changes {
		switch {
		case change.Version != c.number(argVersion) || change.Err != nil:
		case change.Replaced != nil:
			about.lines = append(about.lines, "from: "+quoted(change.Recorded))
			if about.changes, err = w.editLines(a, *change.Replaced); err != nil {
				return about, err
			}
		default:
			about.lines = append(about.lines, "from: "+quoted(change.Recorded))
			notes, err := w.store.ReadNotes(a.Folder)
			if err != nil {
				return about, err
			}
			about.changes = valueDifference("notes", notes.Text(), store.DocumentText(string(change.Notes)))
		}
	}
	return about, nil
}

func documentVersionAsked(w *writer, c call) (subject, error) {
	a, about, err := w.applicationSubject(c.text("id"))
	if err != nil {
		return about, err
	}
	name, err := historyName(w.store, a.Folder, c.text(argFile))
	if err != nil {
		return about, err
	}
	about.lines = append(about.lines, "version: "+strconv.FormatInt(c.number(argVersion), 10))
	// Reading the history first records a file changed outside Rolecall, which a question does
	// not do. The version is then named by its number only.
	versions, err := w.store.DocumentHistory(a.Folder, name)
	if err != nil && !store.WouldWrite(err) {
		return about, err
	}
	for _, v := range versions {
		if v.ID == c.number(argVersion) {
			about.lines = append(about.lines, "from: "+quoted(v.Recorded))
		}
	}
	if !strings.HasSuffix(name, ".md") {
		if c.number("was") != 0 {
			about.lines = append(about.lines, "replaces: the file there now")
		}
		return about, nil
	}
	var texts [2]string
	for i, version := range []int64{c.number("was"), c.number(argVersion)} {
		if version == 0 {
			continue // no file there now
		}
		data, err := w.store.ReadDocumentVersion(a.Folder, name, version)
		if err != nil && !store.WouldWrite(err) {
			return about, documentError(a.Folder, err)
		}
		texts[i] = store.DocumentText(string(data))
	}
	about.changes = valueDifference(argText, texts[0], texts[1])
	return about, nil
}

func factAt(key string) func(*writer, call) (subject, error) {
	return func(w *writer, c call) (subject, error) {
		facts, err := w.store.CurrentEvidence()
		if err != nil {
			return subject{}, err
		}
		for _, fact := range facts {
			if fact.ID == c.number(key) {
				return subject{item: "professional fact " + quoted(fact.Text)}, nil
			}
		}
		return subject{}, &Error{Code: Refused, Reason: "that is not a fact's current version. Read list_evidence again and retry"}
	}
}

// correctedFactAsked is a fact with all that a correction replaces.
func correctedFactAsked(w *writer, c call) (subject, error) {
	out, err := factAt("was")(w, c)
	if err != nil {
		return out, err
	}
	facts, err := w.store.CurrentEvidence()
	for _, fact := range facts {
		if fact.ID == c.number("was") {
			out.now = map[string]any{argText: fact.Text, argSource: fact.Source, "application": fact.Application}
		}
	}
	return out, err
}

// onboardingAsked says which question an answer is to, and which Resume a review is of.
func onboardingAsked(w *writer, c call) (subject, error) {
	out := subject{item: "the Profile"}
	state, err := w.store.Onboarding()
	if err != nil {
		return out, err
	}
	switch c.text("action") {
	case stepAnswer, stepSkip:
		out.lines = []string{"question: " + quoted(state.Question)}
	case "confirm":
		out.lines = []string{"from: " + quoted(state.Name)}
	case "discard":
		out.lines = []string{"from: " + quoted(state.Name)}
		out.changes = valueDifference("draft", state.Draft, "")
	}
	return out, nil
}

// profileFileAsked compares a Profile file with its replacement section by section.
func profileFileAsked(w *writer, c call) (subject, error) {
	file := c.text(argFile)
	doc, err := w.store.ReadProfileDocument(file)
	if err != nil {
		return subject{}, profileError(file, err)
	}
	return subject{item: "Profile file " + quoted(file), changes: sectionLines(string(doc.Bytes()), c.text(argText))}, nil
}

func profileSectionAsked(w *writer, c call) (subject, error) {
	file := c.text(argFile)
	doc, err := w.store.ReadProfileDocument(file)
	if err != nil {
		return subject{}, profileError(file, err)
	}
	out := subject{item: "Profile file " + quoted(file) + ", section " + quoted(c.text("heading"))}
	// The part before the first heading comes first.
	if parts, i := store.ProfileParts(string(doc.Bytes())), int(c.number("section"))+1; i > 0 && i < len(parts) {
		out.now = map[string]any{"body": store.DocumentText(parts[i].Text)}
	}
	return out, nil
}

// sectionLines are the sections that differ between two texts of a Profile file. Sections
// are the same one under the same heading; a heading used twice is counted.
func sectionLines(was, is string) []line {
	byLabel := func(text string) (labels []string, bodies map[string]string) {
		bodies = map[string]string{}
		seen := map[string]int{}
		for _, part := range store.ProfileParts(text) {
			label := "text before the first section"
			if part.Heading != "" {
				label = "section " + quoted(part.Heading)
			}
			if seen[label]++; seen[label] > 1 {
				label += " (" + strconv.Itoa(seen[label]) + ")"
			}
			labels = append(labels, label)
			bodies[label] = store.DocumentText(part.Text)
		}
		return labels, bodies
	}
	oldLabels, before := byLabel(was)
	newLabels, after := byLabel(is)
	var lines []line
	for _, label := range oldLabels {
		body, kept := after[label]
		switch {
		case kept:
			lines = append(lines, valueDifference(label, before[label], body)...)
		case before[label] == "":
			lines = append(lines, line{lineCleared, label + ": removed", 1})
		default:
			lines = append(lines, valueDifference(label, before[label], "")...)
		}
	}
	for _, label := range newLabels {
		if _, had := before[label]; !had && after[label] == "" {
			lines = append(lines, line{lineAdded, label + ": empty", 1})
		} else if !had {
			lines = append(lines, valueDifference(label, "", after[label])...)
		}
	}
	if len(lines) == 0 {
		return []line{{lineChanged, "sections: the same text, in another order or spacing", 1}}
	}
	return lines
}

// formAnswerAsked is the answer the call names, with its value now as argument, the name of
// the one that replaces it.
func formAnswerAsked(argument string) func(*writer, call) (subject, error) {
	return func(w *writer, c call) (subject, error) {
		// The file as it is: an always_ask or out of date answer is still what changes.
		answers, err := w.store.FormAnswers()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return subject{}, err
		}
		values, key := answers.Answers, c.text(argKey)
		if section, field, nested := strings.Cut(key, "."); nested {
			values, _ = values[section].(map[string]any)
			key = field
		}
		now, err := plain(values[key])
		return subject{item: "form answer " + quoted(c.text(argKey)), now: map[string]any{argument: now}}, err
	}
}

func profileVersionAsked(w *writer, c call) (subject, error) {
	kind, e := profileRecordKind(c.text(argFile))
	if e != nil {
		return subject{}, e
	}
	out := subject{item: "a professional fact"}
	if file := c.text(argFile); file != "" {
		out.item = "profile/" + file // one of a fixed list
	}
	versions, err := w.store.ProfileHistory(kind)
	if err != nil {
		return out, err
	}
	to, from := versionIndex(versions, c.number(argVersion)), versionIndex(versions, c.number("was"))
	if to < 0 || from < 0 {
		return out, nil // which the restore itself refuses
	}
	out.lines = append(out.lines, "from: "+quoted(versions[to].Created))
	out.changes = versionLines(kind, versions[from], versions[to])
	return out, nil
}

// versionLines are what going from one version of a Profile record to another changes.
func versionLines(kind string, from, to store.ProfileVersion) []line {
	switch kind {
	case kindDocument:
		return sectionLines(from.Text, to.Text)
	case kindAnswers:
		read := func(v store.ProfileVersion) (call, error) {
			answers, err := store.ParseFormAnswers(store.DocumentText(strings.TrimPrefix(v.Text, "\ufeff")))
			if err != nil {
				return nil, err
			}
			return callOf(answers.Answers)
		}
		before, err := read(from)
		if err == nil {
			var after call
			if after, err = read(to); err == nil {
				return fieldLines(before, after)
			}
		}
		return valueDifference(argText, from.Text, to.Text) // one cannot be read as answers
	}
	var lines []line
	lines = append(lines, valueDifference(argText, from.Text, to.Text)...)
	lines = append(lines, valueDifference("source", from.Source, to.Source)...)
	return append(lines, valueDifference("application", from.Application, to.Application)...)
}

func generalCVAsked(w *writer, _ call) (subject, error) {
	held, err := generalCVFile(w.store)
	if err != nil {
		return subject{}, err
	}
	out := subject{item: "the general CV", state: held.Version}
	if held.Name != "" {
		out.lines = []string{"attached now: " + quoted(held.Name)}
	}
	return out, nil
}

func deletedItemAsked(w *writer, c call) (subject, error) {
	items, err := w.store.DeletedItems()
	if err != nil {
		return subject{}, err
	}
	for _, item := range items {
		if item.ID == c.number("deleted_item") {
			kind := map[string]string{store.DeletedTrack: "Track", store.DeletedRole: "role family", store.DeletedCV: "CV",
				store.DeletedCVFile: "file attached to the general CV", store.DeletedSource: "Source"}[item.Kind]
			lines := []string{"deleted: " + quoted(item.DeletedAt)}
			if c.text("current") != "" {
				lines = append(lines, "replaces: the one there now, which is kept as a deleted item")
			}
			return subject{item: kind + " " + quoted(item.Name), lines: lines, state: item}, nil
		}
	}
	return subject{}, deletedError("", store.ErrNoDeletedItem)
}

func trackAsked(w *writer, c call) (subject, error) {
	revision, err := w.store.TrackRevision(c.text(argName))
	if err != nil {
		return subject{}, trackError(err)
	}
	return subject{item: "Track " + quoted(c.text(argName)), state: revision}, nil
}

func trackOrderAsked(w *writer, _ call) (subject, error) {
	names, err := w.store.Tracks()
	if err != nil {
		return subject{}, err
	}
	now := make([]any, len(names))
	for i, name := range names {
		now[i] = name
	}
	return subject{item: "all Tracks", lines: []string{"order now: " + quotedList(now)}, state: names}, nil
}

func targetRoleAsked(w *writer, c call) (subject, error) {
	roles, err := w.store.TargetRoles()
	if err != nil {
		return subject{}, err
	}
	for _, role := range roles {
		if role.ID == c.text("id") {
			titles := make([]any, len(role.Titles))
			for i, title := range role.Titles {
				titles[i] = title
			}
			return subject{item: "role family " + quoted(role.ID), lines: []string{"track: " + quoted(role.Track), "titles: " + quotedList(titles)}}, nil
		}
	}
	return subject{}, trackError(store.ErrRoleNotFound)
}

// savedRoleAsked is a role family with every value it has now, as saving one replaces them all.
func savedRoleAsked(w *writer, c call) (subject, error) {
	out := subject{item: "role family " + quoted(c.text("id"))}
	roles, err := w.store.TargetRoles()
	if err != nil {
		return out, err
	}
	for _, role := range roles {
		if role.ID == c.text("id") {
			out.now, err = callOf(role)
			out.item += " of the Track " + quoted(role.Track)
		}
	}
	return out, err
}

func positioningAsked(w *writer, c call) (subject, error) {
	out := subject{item: "Track " + quoted(c.text(argName))}
	positioning, err := w.store.TrackPositioning(c.text(argName))
	if err != nil {
		return out, trackError(err)
	}
	out.now, err = callOf(positioning)
	return out, err
}

func trackSuggestionAsked(w *writer, c call) (subject, error) {
	out := subject{item: "a new role family"}
	if creates, _ := c["create_track"].(bool); creates {
		return out, nil
	}
	role, _ := c["role"].(map[string]any)
	positioning, err := w.store.TrackPositioning(strings.TrimSpace(call(role).text("track")))
	if err != nil {
		return out, trackError(err)
	}
	now, err := plain(positioning)
	out.now = map[string]any{"positioning": now}
	return out, err
}

// searchPreferencesAsked compares each category the call saves whole, or resets to what it
// would have without a value of its own, with what is in force now.
func searchPreferencesAsked(w *writer, c call) (subject, error) {
	track := c.text("track")
	out := subject{item: "the default search preferences"}
	if track != "" {
		out.item = "search preferences of the Track " + quoted(track)
	}
	saved, err := w.store.SearchPreferences(track)
	if err != nil {
		return out, preferenceError(err)
	}
	now, err := callOf(saved.Effective)
	if err != nil {
		return out, err
	}
	values, _ := c["values"].(map[string]any)
	replaced := map[string]any{}
	for category := range values {
		replaced[category] = now[category]
	}
	out.now = map[string]any{"values": replaced}
	reset, _ := c["reset"].([]any)
	if len(reset) == 0 {
		return out, nil
	}
	defaults, err := w.store.SearchPreferences("")
	if err != nil {
		return out, preferenceError(err)
	}
	inherited, err := callOf(defaults.Effective)
	if err != nil {
		return out, err
	}
	for _, v := range reset {
		if category, _ := v.(string); saved.Saved[category] {
			out.changes = append(out.changes, differences(category, now[category], inherited[category])...)
		}
	}
	return out, nil
}

func settingsAsked(w *writer, c call) (subject, error) {
	values, _ := c["values"].(map[string]any)
	change := store.SettingsChange{Values: map[string]json.RawMessage{}}
	for key, v := range values {
		raw, err := json.Marshal(v)
		if err != nil {
			return subject{}, err
		}
		change.Values[key] = raw
	}
	lines, err := w.settingLines(c, change)
	return subject{item: "Workspace settings", changes: lines}, err
}

func sourceAsked(w *writer, c call) (subject, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return subject{}, err
	}
	var in editSourceInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return subject{}, err
	}
	change, err := sourceChange(in)
	if err != nil {
		return subject{}, err
	}
	lines, err := w.settingLines(c, change)
	return subject{item: "the Source " + quoted(in.Name), changes: lines}, err
}

// settingLines are what change, made by the call c, changes in each setting. The store works
// it out, as it keeps some of what a call leaves out.
func (w *writer) settingLines(c call, change store.SettingsChange) ([]line, error) {
	change.Revision = store.Revision(c.text("revision"))
	change.Confirmed, _ = c["confirmed"].(bool)
	change.Compile = sweep.CompileBlockers
	was, is, err := w.store.PreviewSettings(change)
	if err != nil {
		return nil, settingsError(err)
	}
	before, err := callOf(was)
	if err != nil {
		return nil, err
	}
	after, err := callOf(is)
	if err != nil {
		return nil, err
	}
	return fieldLines(before, after), nil
}

func templateAsked(w *writer, _ call) (subject, error) {
	ws, _, err := w.store.SettingsRevision()
	return subject{item: "the Template preset", now: map[string]any{"preset": ws.TemplatePreset}}, err
}

func settingVersionAsked(w *writer, c call) (subject, error) {
	history, err := w.store.SettingHistory()
	if err != nil {
		return subject{}, err
	}
	for _, v := range history {
		if v.Version == c.number(argVersion) {
			lines, err := w.settingLines(c, store.SettingsChange{Values: map[string]json.RawMessage{v.Key: v.Value}, Restoring: true})
			return subject{item: "the setting " + argumentName(v.Key), lines: []string{"from: " + quoted(v.At)}, changes: lines}, err
		}
	}
	return subject{}, &Error{Code: NotFound, Reason: "there is no such version; read get_settings with history"}
}
