package screens

import (
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Documents: the lengths a built document is warned about.

// gateSetting is one Documents row. A row with two gates is a range, saved together so that
// both ends can move past each other's old value.
type gateSetting struct {
	ID, Label, Why, Unit string
	Gates                []gateField
}

type gateField struct{ Key, Label string }

var gateSettings = []gateSetting{
	{ID: "resume-length", Label: "Resume length", Why: "From 1 to 10 pages.", Unit: "pages at most", Gates: []gateField{{store.GateResumePages, "Resume length"}}},
	{ID: "letter-length", Label: "Cover letter length", Unit: "words",
		Gates: []gateField{{store.GateLetterMin, "Shortest cover letter"}, {store.GateLetterCap, "Longest cover letter"}}},
	{ID: "key-skills", Label: "Number of Key Skills", Unit: "skills",
		Gates: []gateField{{store.GateSkillsMin, "Fewest Key Skills"}, {store.GateSkillsMax, "Most Key Skills"}}},
}

const gatePath = "/settings/gate"

func (a *app) documentsValue(read *settingsRead) string {
	return strconv.Itoa(read.ws.ResumePageTarget) + "-page resume"
}

func (a *app) documentsPage(page *settingsPage, read *settingsRead) error {
	for _, g := range gateSettings {
		c := &typedControl{post: post{ID: g.ID, Action: a.path(gatePath), Hidden: []hiddenField{{Name: fieldKey, Value: g.ID}}},
			Was: fingerprint(gateValues(read.ws, g)...)}
		for i, value := range gateValues(read.ws, g) {
			in := typedInput{ID: g.ID + "-" + strconv.Itoa(i), Name: g.Gates[i].Key, Value: value, Label: g.Gates[i].Label, Number: true, Unit: "to"}
			if i == len(g.Gates)-1 {
				in.Unit = g.Unit
			}
			c.Inputs = append(c.Inputs, in)
		}
		page.Settings = append(page.Settings, setting{ID: g.ID, Label: g.Label, Why: g.Why, Controls: []control{{Typed: c}}})
	}
	return nil
}

// gateValues are a row's numbers as typed.
func gateValues(ws store.WorkspaceSettings, g gateSetting) []string {
	numbers := map[string]int{store.GateResumePages: ws.ResumePageTarget, store.GateLetterMin: ws.LetterWordMin,
		store.GateLetterCap: ws.LetterWordCap, store.GateSkillsMin: ws.KeySkillsMin, store.GateSkillsMax: ws.KeySkillsMax}
	out := make([]string, len(g.Gates))
	for i, gate := range g.Gates {
		out[i] = strconv.Itoa(numbers[gate.Key])
	}
	return out
}

func (g gateSetting) words(values []string) string {
	return strings.Join(values, " to ") + " " + g.Unit
}

// saveGate is POST /settings/gate: one row's number, or both ends of its range.
func (a *app) saveGate(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		i := slices.IndexFunc(gateSettings, func(g gateSetting) bool { return g.ID == r.FormValue(fieldKey) })
		if i < 0 {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		g := gateSettings[i]
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		was := gateValues(ws, g)
		if overtaken(r, was...) {
			refuseOvertaken(w, t, post{ID: g.ID}, g.words(was), was...)
			return
		}
		now := make([]string, len(g.Gates))
		texts := map[string]string{}
		for i, gate := range g.Gates {
			now[i] = strings.TrimSpace(r.FormValue(gate.Key))
			texts[gate.Key] = now[i]
		}
		var back func() error
		if err = g.check(now); err == nil {
			back, err = a.undoable(expected, settingValue(func(ws store.WorkspaceSettings) map[string]any {
				values := map[string]any{}
				for i, value := range gateValues(ws, g) {
					values[g.Gates[i].Key] = value
				}
				return values
			}),
				func(s *store.Store) error { return s.SetGates(texts) },
				func(s *store.Store, was map[string]any) error {
					back := map[string]string{}
					for key, value := range was {
						back[key] = value.(string)
					}
					return s.SetGates(back)
				}, staleSetting)
		}
		if err != nil {
			refuse(w, t, g.ID, err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageDocuments}, saved{ID: g.ID, Message: "Saved · " + g.Label + ": " + g.words(now),
			Undo: g.Label + " back to " + g.words(was), Back: back})
	}
}

// check words a range's refusal for the two boxes in front of the Owner; the store has the
// last word on every number.
func (g gateSetting) check(values []string) error {
	if len(values) == 1 {
		return nil
	}
	low, err1 := strconv.Atoi(values[0])
	high, err2 := strconv.Atoi(values[1])
	if err1 != nil || err2 != nil {
		return errors.New("enter whole numbers in both boxes")
	}
	if low > high {
		return errors.New("the first number must be lower than the second")
	}
	return nil
}
