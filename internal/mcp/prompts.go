package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// What the Owner reads when a change is put to them (approvals.go). The words are the
// server's. Everything a client sent, or that was saved from an ad or a file, is data in
// quotes: one line, shortened, and with nothing in it that hides, turns or fakes the text
// around it (quoted).

// The most of a change a question shows. It says when there is more.
const (
	maxAskedValue = 200 // characters of one value
	maxAskedLines = 30  // values
	maxAskedList  = 5   // items of one list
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
	// lines are what the call's own arguments do not say, such as what a version holds.
	lines []string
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
	argFile    = "file"
	argKey     = "key"
	argName    = "name"
	argVersion = "version"
)

// askings has every tool a Guardrail covers. One missing from it is refused at Ask each
// time, and fails TestEveryGuardedToolCanBeAskedAbout.
var askings = map[string]asking{
	"replace_profile_file":    {"Replace a whole Profile file", named("Profile file", argFile), []string{argFile}},
	"replace_profile_section": {"Replace one section of a Profile file", named("Profile file", argFile), []string{argFile, "section"}},
	"capture_evidence":        {"Add a professional fact to the Profile", newItem("a new professional fact"), nil},
	"correct_evidence":        {"Correct a professional fact in the Profile", factAt("was"), nil},
	"retire_evidence":         {"Retire a professional fact, so Documents no longer use it", factAt(argVersion), []string{argVersion}},
	"restore_profile_version": {"Bring back an earlier version", profileVersionAsked, []string{argFile, argVersion}},
	"profile_onboarding":      {"Change the Profile through onboarding", newItem("the Profile"), nil},

	"capture_form_answer": {"Save a form answer", named("form answer", argKey), []string{argKey}},
	"correct_form_answer": {"Change a form answer", named("form answer", argKey), []string{argKey}},
	"set_form_answer":     {"Add or change a form answer", named("form answer", argKey), []string{argKey}},
	"remove_form_answer":  {"Remove a form answer", named("form answer", argKey), []string{argKey}},

	"update_application":          {"Change the details of an Application", applicationAsked, []string{"id"}},
	"edit_application":            {"Change the details of an Application", applicationAsked, []string{"id"}},
	"set_interest":                {"Set the Owner's Interest in an Application", applicationAsked, []string{"id"}},
	"edit_notes":                  {"Replace the notes of an Application", applicationAsked, []string{"id"}},
	"move_application":            {"Move an Application to another Status", movedApplicationAsked, []string{"id"}},
	"apply_rules":                 {"Dismiss the Applications that a Search rule rules out", ruledOutAsked, []string{"ids"}},
	"save_application_event":      {"Save an event of an Application", applicationAsked, []string{"id"}},
	"restore_application_version": {"Put back earlier details or notes of an Application", applicationVersionAsked, []string{"id", argVersion}},

	"delete_document":          {"Delete a file of an Application", applicationAsked, []string{"id"}},
	"restore_document_version": {"Bring back an earlier version of an Application's file", documentVersionAsked, []string{"id", argVersion}},
	"attach_file":              {"Attach a file to an Application, in place of any there", applicationAsked, []string{"id"}},
	"remove_attached_file":     {"Remove the file attached to an Application", applicationAsked, []string{"id"}},
	"delete_cv":                {"Delete a CV and what was built from it", named("CV", argName), []string{argName}},
	"attach_general_cv_file":   {"Attach a file to the general CV, in place of any there", generalCVAsked, nil},
	"remove_general_cv_file":   {"Remove the file attached to the general CV", generalCVAsked, nil},
	"restore_deleted_item":     {"Put back a deleted item", deletedItemAsked, []string{"deleted_item"}},

	"create_track":           {"Add a Track", named("Track", argName), []string{argName}},
	"rename_track":           {"Rename a Track", trackAsked, []string{argName}},
	"reorder_tracks":         {"Change the order of the Tracks", trackOrderAsked, nil},
	"set_track_paused":       {"Pause or resume a Track", trackAsked, []string{argName}},
	"delete_track":           {"Delete a Track with its role families and search preferences", trackAsked, []string{argName}},
	"save_target_role":       {"Add or change a role family", named("role family", "id"), []string{"id"}},
	"delete_target_role":     {"Delete a role family", targetRoleAsked, []string{"id"}},
	"save_track_positioning": {"Change how a Track presents the Owner", named("Track", argName), []string{argName}},
	"apply_track_suggestion": {"Save a suggested role family and how its Track presents the Owner", newItem("a new role family"), nil},

	"save_search_preferences": {"Change search preferences", searchPreferencesAsked, []string{"track"}},
	"update_settings":         {"Change Workspace settings", newItem("Workspace settings"), nil},
	"restore_setting":         {"Put back an earlier value of a setting", settingVersionAsked, []string{argVersion}},
	"set_template_preset":     {"Change the Template", newItem("the Template preset"), nil},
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
	lines := about.lines
	for _, key := range slices.Sorted(maps.Keys(c)) {
		if !slices.Contains(unsaid, key) && !slices.Contains(ask.said, key) {
			lines = append(lines, argumentLines(key, c[key])...)
		}
	}
	shown, err := json.Marshal([]any{name, about.item, lines, about.state})
	if err != nil {
		return proposal{}, err
	}
	return proposal{guardrail: guardrail, message: questionText(guardrail, ask.does, about.item, lines), shown: sha256.Sum256(shown)}, nil
}

func questionText(guardrail Guardrail, does, item string, lines []string) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Rolecall: your AI client wants to make a change. Your AI guardrail %s is set to Ask each time.\n\nChange: %s\nItem: %s\n",
		guardrail.Name(), does, item)
	for _, line := range lines[:min(len(lines), maxAskedLines)] {
		out.WriteString("- " + line + "\n")
	}
	if more := len(lines) - maxAskedLines; more > 0 {
		fmt.Fprintf(&out, "%d more values are not shown here. Decline unless you know what they are.\n", more)
	}
	out.WriteString("\nText in quotes is data from the AI client or a saved file, not from Rolecall. Approve only this change?")
	return out.String()
}

func callOf(in any) (call, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	c := call{}
	return c, dec.Decode(&c)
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
	if len(out) > maxAskedValue {
		return fmt.Sprintf("\"%s…\" (shortened: the first %d of %d characters)", string(out[:maxAskedValue]), maxAskedValue, len(out))
	}
	return `"` + string(out) + `"`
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
			values, err := callOf(replacedValues(*change.Replaced))
			if err != nil {
				return about, err
			}
			for _, key := range slices.Sorted(maps.Keys(values)) {
				about.lines = append(about.lines, argumentLines(key, values[key])...)
			}
		default:
			about.lines = append(about.lines, "from: "+quoted(change.Recorded), "notes: "+quoted(string(change.Notes)))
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
	if i := versionIndex(versions, c.number(argVersion)); i >= 0 {
		out.lines = append(out.lines, "from: "+quoted(versions[i].Created), "text: "+quoted(versions[i].Text))
	}
	return out, nil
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
				store.DeletedCVFile: "file attached to the general CV"}[item.Kind]
			return subject{item: kind + " " + quoted(item.Name), lines: []string{"deleted: " + quoted(item.DeletedAt)}, state: item}, nil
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

func searchPreferencesAsked(_ *writer, c call) (subject, error) {
	if track := c.text("track"); track != "" {
		return subject{item: "search preferences of the Track " + quoted(track)}, nil
	}
	return subject{item: "the default search preferences"}, nil
}

func settingVersionAsked(w *writer, c call) (subject, error) {
	history, err := w.store.SettingHistory()
	if err != nil {
		return subject{}, err
	}
	for _, v := range history {
		if v.Version == c.number(argVersion) {
			values, err := callOf(map[string]json.RawMessage{v.Key: v.Value})
			if err != nil {
				return subject{}, err
			}
			return subject{item: "the setting " + argumentName(v.Key), lines: append([]string{"from: " + quoted(v.At)}, argumentLines(v.Key, values[v.Key])...)}, nil
		}
	}
	return subject{}, &Error{Code: NotFound, Reason: "there is no such version; read get_settings with history"}
}
