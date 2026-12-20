package screens

import (
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Documents

// gateSetting is one Documents row: its workspace.json key, its label and the unit it
// counts.
type gateSetting struct{ Key, Label, Unit string }

// gateSettings lists the Build targets and limits shown in Documents Settings.
var gateSettings = []gateSetting{
	{store.GateResumePages, "Resume page target", "pages"},
	{store.GateLetterCap, "Cover letter maximum", "words"},
	{store.GateLetterMin, "Cover letter minimum", "words"},
	{store.GateSkillsMin, "Key Skills minimum", "skills"},
	{store.GateSkillsMax, "Key Skills maximum", "skills"},
}

// findGate is the gate a workspace.json key names.
func findGate(key string) (gateSetting, bool) {
	for _, g := range gateSettings {
		if g.Key == key {
			return g, true
		}
	}
	return gateSetting{}, false
}

// gateNumber is a gate's current value.
func gateNumber(ws store.WorkspaceSettings, key string) int {
	switch key {
	case store.GateResumePages:
		return ws.ResumePageTarget
	case store.GateLetterCap:
		return ws.LetterWordCap
	case store.GateLetterMin:
		return ws.LetterWordMin
	case store.GateSkillsMin:
		return ws.KeySkillsMin
	}
	return ws.KeySkillsMax
}

// gateRange is the bound the other gate of the pair sets, as its form shows it.
func gateRange(ws store.WorkspaceSettings, key string) string {
	switch key {
	case store.GateResumePages:
		return "1 to 10 pages. Longer Resumes trigger a warning."
	case store.GateLetterCap:
		return fmt.Sprintf("above the minimum, %d", ws.LetterWordMin)
	case store.GateLetterMin:
		return fmt.Sprintf("below the maximum, %d", ws.LetterWordCap)
	case store.GateSkillsMin:
		return fmt.Sprintf("at most the maximum, %d", ws.KeySkillsMax)
	}
	return fmt.Sprintf("at least the minimum, %d", ws.KeySkillsMin)
}

// gateRows are the Documents rows with their current values and where they come from.
func (a *app) gateRows(ws store.WorkspaceSettings) []settingRow {
	rows := make([]settingRow, len(gateSettings))
	for i, g := range gateSettings {
		rows[i] = settingRow{Label: g.Label, Value: strconv.Itoa(gateNumber(ws, g.Key)), Unit: g.Unit,
			Origin: originOf(ws.Set[g.Key]), Actions: []rowAction{a.editAction(a.path("/settings/gate") + "?key=" + urlQueryEscape(g.Key))}}
	}
	return rows
}

// gateForm is one Documents row's dialog, showing the bound its pair sets.
func (a *app) gateForm(ws store.WorkspaceSettings, g gateSetting, value string, rev store.Revision, errMsg, conflict string) settingsForm {
	f := field{ID: fieldValue, Name: fieldValue, Label: g.Label, Value: value, Kind: kindNumber, Hint: gateRange(ws, g.Key)}
	if errMsg != "" {
		f.Error, f.Hint = errMsg, ""
	}
	return settingsForm{
		Title: "Edit " + g.Label, Action: a.path("/settings/gate"),
		Fields:   []field{f},
		Hidden:   []hiddenField{{Name: fieldKey, Value: g.Key}, {Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save " + g.Label},
		Conflict: conflict,
	}
}

// gateHandler serves GET /settings/gate?key=….
func (a *app) gateHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g, ok := findGate(r.URL.Query().Get(fieldKey))
		if !ok {
			http.Error(w, "There is no such document gate.", http.StatusNotFound)
			return
		}
		ws, rev, err := a.workspace.SettingsRevision()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		draw(w, t, "settings-form", a.gateForm(ws, g, strconv.Itoa(gateNumber(ws, g.Key)), rev, "", ""))
	}
}

// saveGate is POST /settings/gate: one Build gate, from its typed number. A refused value
// keeps what was typed and says how to fix it, and writes nothing.
func (a *app) saveGate(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g, ok := findGate(r.FormValue(fieldKey))
		if !ok {
			draw(w, t, "feedback", feedback{Message: "There is no such document gate."})
			return
		}
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		typed := strings.TrimSpace(r.FormValue(fieldValue))
		was := strconv.Itoa(gateNumber(ws, g.Key))
		if err := a.workspace.Expect(rev).SetGate(g.Key, typed); err != nil {
			conflict := ""
			if err == store.ErrWorkspaceChanged {
				if now, e := a.workspace.Settings(); e == nil {
					conflict = conflictText(g.Label, strconv.Itoa(gateNumber(now, g.Key)))
				}
			}
			now, _, _ := a.workspace.SettingsRevision()
			draw(w, t, "settings-form", a.gateForm(now, g, typed, rev, err.Error(), conflict))
			return
		}
		n, _ := strconv.Atoi(typed)
		a.answerSettings(w, t, groupDocuments, feedback{
			Message: fmt.Sprintf("Saved %s: %d %s", g.Label, n, g.Unit),
			Undo:    a.undoLog.record(fmt.Sprintf("%s back to %s %s", g.Label, was, g.Unit), a.undoGate(g.Key, was))})
	}
}

// undoGate puts a Build gate back as it was, through the same store write.
func (a *app) undoGate(key, was string) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).SetGate(key, was)
	}
}
