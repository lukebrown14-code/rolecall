package screens

import (
	"cmp"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Reusable answers: profile/form-answers.yml as the questions a form asks, each changed where
// it is shown. The key an answer is stored under never shows.

const (
	profileAnswerPath = "/profile/answer"
	answerAccept      = "accept"
	answerDecline     = "decline"
	answerYes         = "true"
	answerNo          = "false"

	groupIdentity  = "Identity"
	groupAddress   = "Address"
	groupPhone     = "Phone"
	groupLinks     = "Links"
	groupRights    = "Work rights"
	groupQuestions = "Common questions"
	groupDeclares  = "Declarations and consents"
	groupDiversity = "Diversity"
)

// profileAnswers is the page: a setting for each answer, or why they cannot be read.
type profileAnswers struct {
	Settings []setting
	Problem  string
}

// answerSections are the file's sections as the page groups them, in order. The top level has
// no name of its own.
var answerSections = []struct{ Key, Group string }{
	{"identity", groupIdentity}, {"address", groupAddress}, {"phone", groupPhone}, {"links", groupLinks}, {"work_rights", groupRights},
	{"questions", groupQuestions}, {"", groupQuestions}, {"declarations", groupDeclares}, {"consents", groupDeclares}, {"diversity", groupDiversity},
}

// answerLabels are the questions whose key does not read as one.
var answerLabels = map[string]string{
	"identity.legal_first": "Legal first name", "identity.legal_middle": "Legal middle name", "identity.legal_last": "Legal last name",
	"address.city": "City or suburb", "phone.display": "Phone, as written", "phone.compact": "Phone, no spaces",
	"links.linkedin": "LinkedIn", "links.github": wordGitHub, "work_rights.visa": groupRights, "work_rights.needs_sponsorship": "Do you need sponsorship?",
	"work_rights.notice": "Notice period", "consents.privacy_statement": "Privacy statement", "consents.marketing_opt_ins": "Marketing messages",
	"declarations.default": "Any other declaration", "questions.drivers_licence": "Driver’s licence",
}

func answerLabel(key string) string {
	if label := answerLabels[key]; label != "" {
		return label
	}
	_, field, found := strings.Cut(key, ".")
	if !found {
		field = key
	}
	words := strings.ReplaceAll(field, "_", " ")
	if rest, ok := strings.CutPrefix(words, "years "); ok {
		return "Years of " + rest
	}
	return capital(words)
}

// capital starts text with a capital letter.
func capital(text string) string {
	r := []rune(text)
	if len(r) == 0 {
		return text
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

func answerID(key string) string { return "answer-" + cssID(key) }

// formAnswers reads the file and the revision an edit of it carries. No file holds nothing.
func (a *app) formAnswers() (answers store.FormAnswers, revision string, err error) {
	doc, err := a.workspace.FormAnswersDocument()
	if err != nil {
		return answers, "", err
	}
	answers, err = a.workspace.FormAnswers()
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return answers, doc.Revision(), err
}

// answerText is an answer as the file holds it, or "".
func answerText(answers store.FormAnswers, key string) string {
	section, field, found := strings.Cut(key, ".")
	value := answers.Answers[section]
	if found {
		in, _ := value.(map[string]any)
		value = in[field]
	}
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

// answerKeys are the answers saved and the common questions that are not, in page order.
func answerKeys(answers store.FormAnswers) []string {
	saved := map[string][]string{}
	for key, value := range answers.Answers {
		if in, ok := value.(map[string]any); ok {
			for field := range in {
				saved[key] = append(saved[key], key+"."+field)
			}
		} else if key != "schema" && key != "unknown_policy" {
			saved[""] = append(saved[""], key)
		}
	}
	for _, q := range answers.Common(time.Now()) {
		section, _, _ := strings.Cut(q.Key, ".")
		if q.State != store.FormAskOnForm && !slices.Contains(saved[section], q.Key) {
			saved[section] = append(saved[section], q.Key)
		}
	}
	var keys []string
	for _, s := range answerSections {
		slices.Sort(saved[s.Key])
		keys = append(keys, saved[s.Key]...)
	}
	return keys
}

func answerGroup(key string) string {
	section, _, found := strings.Cut(key, ".")
	if !found {
		section = ""
	}
	for _, s := range answerSections {
		if s.Key == section {
			return s.Group
		}
	}
	return groupQuestions
}

func (a *app) loadAnswers(page *profilePage) error {
	answers, revision, err := a.formAnswers()
	page.Answers = &profileAnswers{}
	if err != nil {
		page.Answers.Problem = "Your saved answers could not be read: " + a.problem(err)
		return nil
	}
	common := map[string]store.CommonAnswer{}
	for _, q := range answers.Common(a.clock()) {
		common[q.Key] = q
	}
	group := ""
	for _, key := range answerKeys(answers) {
		row := a.answerSetting(key, answerText(answers, key), revision)
		if q, ok := common[key]; ok {
			row.Label = q.Question
			if q.State == store.FormOutOfDate {
				row.Why = "Saved more than a month ago. Check it is still right."
			}
		}
		if g := answerGroup(key); g != group {
			row.Heading, group = g, g
		}
		page.Answers.Settings = append(page.Answers.Settings, row)
	}
	return nil
}

func (a *app) answerSetting(key, value, revision string) setting {
	id := answerID(key)
	p := post{ID: id, Action: a.path(profileAnswerPath), Hidden: []hiddenField{{fieldKey, key}, {hiddenRevision, revision}}}
	row := setting{ID: id, Label: answerLabel(key)}
	switch {
	case strings.HasPrefix(key, "consents."):
		row.Controls = []control{choices(p, row.Label, fieldValue, []choice{{answerAccept, "Accept"}, {answerDecline, "Decline"}, {store.FormAlwaysAsk, "Ask me"}}, value)}
	case key == "work_rights.needs_sponsorship":
		row.Controls = []control{choices(p, row.Label, fieldValue, []choice{{answerYes, labelYes}, {answerNo, "No"}}, value)}
	default:
		if value == store.FormAlwaysAsk {
			value, row.Why = "", "You chose to be asked this each time."
		}
		row.Controls = []control{typed(p, typedInput{Value: value, Label: row.Label})}
	}
	return row
}

// saveFormAnswer is POST /profile/answer: one answer set, or taken away when left empty.
func (a *app) saveFormAnswer(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, value := r.FormValue(fieldKey), oneLine(r.FormValue(fieldValue))
		id := answerID(key)
		answers, revision, err := a.formAnswers()
		if err != nil {
			refuse(w, t, id, errors.New("your saved answers could not be read: "+a.problem(err)))
			return
		}
		if !slices.Contains(answerKeys(answers), key) {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		was := answerText(answers, key)
		if was != store.FormAlwaysAsk && overtaken(r, was) {
			refuseOvertaken(w, t, post{ID: id}, was, was)
			return
		}
		label, at := answerLabel(key), url.Values{paramView: {answersView}}
		if value == was || value == "" && was == store.FormAlwaysAsk {
			a.answerProfile(w, t, at, feedback{Message: "No changes to " + label})
			return
		}
		var wrote string
		undo := a.undoLog.changeOf(undoTarget{setting: id}, func() (string, undoFunc) {
			wrote, err = a.workspace.ChangeFormAnswer(key, answerValue(value), revision)
			if err != nil && !store.Made(err) {
				return "", nil
			}
			return "Profile · " + label + " saved", a.answerUndo(key, was, wrote)
		})
		if err != nil && !store.Made(err) {
			refuse(w, t, id, answerRefusal(err))
			return
		}
		a.answerProfile(w, t, at, feedback{Message: cmp.Or(label, key) + " saved" + a.warning(err), Undo: undo})
	}
}

// answerValue is a typed value as the store takes it: nil takes the answer away.
func answerValue(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func (a *app) answerUndo(key, was, wrote string) undoFunc {
	return func() (string, error) {
		_, err := a.workspace.ChangeFormAnswer(key, answerValue(was), wrote)
		switch {
		case err == nil, store.Made(err):
			return "", err
		case errors.Is(err, store.ErrProfileFileChanged):
			return "", lostUndo("Profile · Not undone · your answers changed since.")
		}
		return "", errors.New("Profile · Not undone · " + a.problem(err))
	}
}

func answerRefusal(err error) error {
	switch {
	case errors.Is(err, store.ErrProfileFileChanged):
		return errors.New("your answers changed while this was saving. Try again")
	case errors.Is(err, store.ErrFormAnswerValue):
		return errors.New("this question does not take that answer")
	}
	return err
}
