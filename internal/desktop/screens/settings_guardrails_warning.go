package screens

import (
	"errors"
	"html/template"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Loosening a Guardrail needs the Owner to accept a warning first (ADR-0024). The server
// decides what loosens, in the order Block, Ask each time, Allow, against the mode in force,
// and the warning is what the Owner accepted for exactly those modes: the form that accepts
// it carries the mode each Guardrail held when the warning was drawn (fieldHeld), and the
// change is written only if they still hold, in the same transaction.

const (
	guardrailAllPath = "/settings/guardrails/all"
	guardrailsAll    = "guardrail-all"
	fieldHeld        = "held"
	fieldAccepts     = "accept"
)

// settleAttempts is how often a request retries when the modes change under it, which only
// another window or program can make them do.
const settleAttempts = 3

// guardrailModeLabel is a mode as the Owner reads it.
func guardrailModeLabel(mode store.GuardrailMode) string {
	if c, offered := guardrailChoice(mode); offered {
		return c.Label
	}
	return string(mode)
}

// loosens reports whether going from one mode to another lets a client do more.
func loosens(from, to store.GuardrailMode) bool { return from != to && from.Stricter(to) == from }

// guardrailWarning is the dialog that says what a looser mode lets the AI change.
type guardrailWarning struct {
	Action string
	Hidden []hiddenField
	Risks  []guardrailRisk
	// Asks reports that nothing in Risks goes to Allow, so the Owner is still asked.
	Asks bool
}

// guardrailRisk is one Guardrail the change loosens.
type guardrailRisk struct{ Name, From, To, Could string }

// changeGuardrails makes change in force when it is safe to, and otherwise says why not. It
// is the whole of what a mode button and Set all do. row is the setting that answers a
// refusal, and fields what the buttons posted, so that the warning can post it again.
func (a *app) changeGuardrails(w http.ResponseWriter, r *http.Request, t *template.Template, row, action string,
	fields []hiddenField, change map[store.Guardrail]store.GuardrailMode, saved string) {
	for range settleAttempts {
		now, err := a.workspace.GuardrailModes()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		seen := map[store.Guardrail]store.GuardrailMode{}
		for g := range change {
			seen[g] = now[g]
		}
		if risks := guardrailRisks(now, change); len(risks) > 0 && !accepted(r, seen) {
			w.Header().Set("HX-Retarget", "#dialog-body")
			w.Header().Set("HX-Reswap", "innerHTML")
			draw(w, t, "guardrail-warning", guardrailWarning{Action: action, Risks: risks, Hidden: warningFields(fields, seen),
				Asks: !slices.Contains(slices.Collect(maps.Values(change)), store.GuardrailAllow)})
			return
		}
		switch err := a.workspace.SetGuardrailModesFrom(seen, change); {
		case errors.Is(err, store.ErrGuardrailsChanged):
			continue
		case err != nil:
			refuse(w, t, row, err)
			return
		}
		a.answerSettings(w, r, t, settingsView{Page: pageGuardrails}, feedback{Message: "Saved · " + saved})
		return
	}
	refuse(w, t, row, store.ErrWorkspaceChanged)
}

// guardrailRisks are the Guardrails in change that now hold a stricter mode than it asks.
func guardrailRisks(now, change map[store.Guardrail]store.GuardrailMode) []guardrailRisk {
	var risks []guardrailRisk
	for _, g := range store.Guardrails {
		to, asked := change[g]
		if asked && loosens(now[g], to) {
			unlessAsked := "without asking you."
			if to == store.GuardrailAsk {
				unlessAsked = "once you approve."
			}
			risks = append(risks, guardrailRisk{Name: g.Name(), From: guardrailModeLabel(now[g]), To: guardrailModeLabel(to),
				Could: "It could " + guardrailCould[g] + ", " + unlessAsked})
		}
	}
	return risks
}

// accepted reports whether the request carries an acceptance of the modes in seen, and no
// others.
func accepted(r *http.Request, seen map[store.Guardrail]store.GuardrailMode) bool {
	if r.FormValue(fieldAccepts) == "" {
		return false
	}
	told := map[store.Guardrail]store.GuardrailMode{}
	for _, v := range r.PostForm[fieldHeld] {
		g, mode, _ := strings.Cut(v, ":")
		told[store.Guardrail(g)] = store.GuardrailMode(mode)
	}
	return len(told) == len(seen) && !slices.ContainsFunc(store.Guardrails, func(g store.Guardrail) bool {
		mode, asked := seen[g]
		return asked && told[g] != mode
	})
}

// warningFields are what pressing Accept the risk posts: what the buttons posted, the modes
// the warning describes and the acceptance.
func warningFields(fields []hiddenField, seen map[store.Guardrail]store.GuardrailMode) []hiddenField {
	out := slices.Clone(fields)
	for _, g := range store.Guardrails {
		if mode, ok := seen[g]; ok {
			out = append(out, hiddenField{Name: fieldHeld, Value: string(g) + ":" + string(mode)})
		}
	}
	return append(out, hiddenField{Name: fieldAccepts, Value: "1"})
}

// guardrailsAllRow is the Set all row, above the six. When the six differ no button is
// pressed and it says Mixed, so it never states a protection the Workspace does not have.
func (a *app) guardrailsAllRow(modes map[store.Guardrail]store.GuardrailMode) setting {
	common, mixed := modes[store.Guardrails[0]], false
	for _, g := range store.Guardrails {
		mixed = mixed || modes[g] != common
	}
	selected := string(common)
	var controls []control
	if mixed {
		selected = ""
	}
	controls = append(controls, choices(post{ID: guardrailsAll, Action: a.path(guardrailAllPath)}, "Set all", fieldMode, guardrailChoices, selected))
	if mixed {
		controls = append(controls, control{Note: "Mixed. The six are not all set the same."})
	}
	return setting{ID: guardrailsAll, Label: "Set all", Why: "Sets all six at once. You can still change one afterwards.", Controls: controls}
}

// saveAllGuardrails is POST /settings/guardrails/all: every Guardrail to one mode, in one
// transaction, with one warning when any of them loosens.
func (a *app) saveAllGuardrails(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mode := store.GuardrailMode(r.FormValue(fieldMode))
		picked, offered := guardrailChoice(mode)
		if !offered {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		change := map[store.Guardrail]store.GuardrailMode{}
		for _, g := range store.Guardrails {
			change[g] = mode
		}
		a.changeGuardrails(w, r, t, guardrailsAll, a.path(guardrailAllPath), []hiddenField{{Name: fieldMode, Value: picked.Value}}, change, "Set all: "+picked.Label)
	}
}

// guardrailLimits close the page: what no mode lifts, and what Guardrails cannot stop.
var guardrailLimits = []setting{
	{ID: "guardrail-protected", Label: "Always protected", Why: "Allow does not lift any of these.", Controls: []control{{Items: []string{
		"Links in your Profile. Only you can trust a link, so Rolecall never opens one your AI client added until you have checked it.",
		"Your Status history. It only ever grows, so you can always see what happened and when.",
		"Your Applications. An AI client can never delete one.",
		"Backups and Workspaces. An AI client cannot make, restore or switch them, so it can never swap out everything you have.",
		"Your newer changes. An AI client that read an older copy of your settings or a Profile file cannot save over them, and Rolecall still keeps the copies it makes of what is replaced.",
		"The changes that matter most, such as deleting a Track. Your AI client has to confirm that you asked for one, which guards against a slip. Rolecall cannot check that you did.",
		"Submitting an application. Your AI client needs your approval before it sends one to an employer.",
	}}}},
	{ID: "guardrail-limits", Label: "What Guardrails do not cover", Controls: []control{{Items: []string{
		"Some AI clients can answer an Ask each time prompt automatically, so it is weaker than Block. Only Block rests on Rolecall alone.",
		"Guardrails do not stop an AI client that has direct access to the Workspace files. It can change them without Rolecall.",
	}}}},
}
