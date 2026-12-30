package screens

import (
	"html/template"
	"net/http"
	"slices"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// AI guardrails is what an AI client may change without the Owner (ADR-0024). The MCP server
// enforces the modes; this page is the only place that sets them.

const (
	guardrailPath  = "/settings/guardrail"
	fieldGuardrail = "guardrail"
)

// guardrailChoices are the modes the page offers and takes.
var guardrailChoices = []choice{
	{Value: string(store.GuardrailBlock), Label: "Block"},
	{Value: string(store.GuardrailAsk), Label: "Ask each time"},
	{Value: string(store.GuardrailAllow), Label: "Allow"},
}

// guardrailChoice is the choice that sets mode, or false for a mode the page does not offer.
func guardrailChoice(mode store.GuardrailMode) (choice, bool) {
	i := slices.IndexFunc(guardrailChoices, func(c choice) bool { return c.Value == string(mode) })
	if i < 0 {
		return choice{}, false
	}
	return guardrailChoices[i], true
}

// guardrailCovers says what each Guardrail covers.
var guardrailCovers = map[store.Guardrail]string{
	store.GuardrailProfile:      "Your Profile and the facts in it.",
	store.GuardrailFormAnswers:  "The answers you reuse on application forms.",
	store.GuardrailApplications: "An Application’s details, Status, Interest, notes and events, and dismissing by a Search rule.",
	store.GuardrailDocuments:    "Deleting a Document or CV, attaching and removing files, and bringing back earlier versions.",
	store.GuardrailTracks:       "Your Tracks, their role families and how each one presents you.",
	store.GuardrailSettings:     "Where and how Rolecall searches, job boards, document limits and the Template.",
}

// guardrailCould is what a client could do under each Guardrail that does not block it, as the
// warning says it after "It could".
var guardrailCould = map[store.Guardrail]string{
	store.GuardrailProfile:      "change your Profile and the facts in it",
	store.GuardrailFormAnswers:  "change or remove the answers you reuse on application forms",
	store.GuardrailApplications: "change an Application’s details, Status, Interest, notes and events, or dismiss it by a Search rule",
	store.GuardrailDocuments:    "delete a Document or CV, replace or remove an attached file, or bring back an earlier version",
	store.GuardrailTracks:       "add, change or delete your Tracks and role families, and change how each Track presents you",
	store.GuardrailSettings:     "change where and how Rolecall searches, your job boards, your document limits and the Template",
}

// guardrailEffect is a mode in plain words.
func guardrailEffect(mode store.GuardrailMode) string {
	switch mode {
	case store.GuardrailAllow:
		return "The change goes ahead."
	case store.GuardrailAsk:
		return "Your AI client asks you first, and only your approval lets the change go ahead."
	case store.GuardrailBlock:
	}
	return "Rolecall refuses the change."
}

func guardrailID(g store.Guardrail) string { return "guardrail-" + string(g) }

// guardrailsValue is AI guardrails in the directory.
func (a *app) guardrailsValue(read *settingsRead) string {
	count := map[store.GuardrailMode]int{}
	for _, mode := range read.guardrails {
		count[mode]++
	}
	all := len(read.guardrails)
	switch blocked, asking := count[store.GuardrailBlock], count[store.GuardrailAsk]; {
	case all == 0:
		return ""
	case blocked == all:
		return "All blocked"
	case asking == all:
		return "All ask each time"
	case blocked > 0:
		return strconv.Itoa(blocked) + " of " + strconv.Itoa(all) + " blocked"
	case asking > 0:
		return strconv.Itoa(asking) + " of " + strconv.Itoa(all) + " ask each time"
	}
	return "All allowed"
}

func (a *app) guardrailsPage(page *settingsPage, read *settingsRead) error {
	page.Settings = append(page.Settings, a.guardrailsAllRow(read.guardrails))
	for _, g := range store.Guardrails {
		mode := read.guardrails[g]
		row := choices(post{ID: guardrailID(g), Action: a.path(guardrailPath), Hidden: []hiddenField{{Name: fieldGuardrail, Value: string(g)}}},
			g.Name(), fieldMode, guardrailChoices, string(mode))
		page.Settings = append(page.Settings, setting{ID: guardrailID(g), Label: g.Name(), Why: guardrailCovers[g],
			Controls: []control{row, {Note: guardrailEffect(mode)}}})
	}
	page.Settings = append(page.Settings, guardrailLimits...)
	return nil
}

// saveGuardrail is POST /settings/guardrail: one Guardrail's mode. It offers no Undo, which
// would loosen a Guardrail without asking the Owner first.
func (a *app) saveGuardrail(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g, mode := store.Guardrail(r.FormValue(fieldGuardrail)), store.GuardrailMode(r.FormValue(fieldMode))
		picked, offered := guardrailChoice(mode)
		if !offered || !slices.Contains(store.Guardrails, g) {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		a.changeGuardrails(w, r, t, guardrailID(g), a.path(guardrailPath), []hiddenField{{Name: fieldGuardrail, Value: string(g)}, {Name: fieldMode, Value: picked.Value}},
			map[store.Guardrail]store.GuardrailMode{g: mode}, g.Name()+": "+picked.Label)
	}
}
