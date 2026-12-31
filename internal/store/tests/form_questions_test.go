package store_test

import (
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func parsed(t *testing.T, text string) store.FormAnswers {
	t.Helper()
	answers, err := store.ParseFormAnswers(text)
	if err != nil {
		t.Fatal(err)
	}
	return answers
}

func states(answers store.FormAnswers, day string) map[string]string {
	today, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err)
	}
	out := map[string]string{}
	for _, c := range answers.Common(today) {
		out[c.Key] = c.State
	}
	return out
}

func TestCommonQuestionStates(t *testing.T) {
	t.Parallel()
	got := states(parsed(t, `schema: 1
work_rights:
  visa_expiry: "2028-01-01"
consents:
  privacy_statement: always_ask
questions:
  current_pay: "90000"
  travel_plans: "None"
  relatives_at_company: "No"
answered:
  current_pay: "2026-01-01"
`), "2026-01-30")
	for key, want := range map[string]string{
		"work_rights.visa_expiry":           "saved",
		"consents.privacy_statement":        "always_ask",
		"declarations.criminal_convictions": "unanswered",
		"questions.current_pay":             "saved",
		"questions.travel_plans":            "out_of_date", // saved with no date
		"questions.relatives_at_company":    "ask_on_form",
		"declarations.answers_true":         "ask_on_form",
	} {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
}

func TestPayAndTravelAreAskedAgainAfter30Days(t *testing.T) {
	t.Parallel()
	answers := parsed(t, "questions:\n  current_pay: \"90000\"\nanswered:\n  current_pay: \"2026-01-01\"\n")
	for day, want := range map[string]string{"2026-01-30": "saved", "2026-01-31": "out_of_date"} {
		if got := states(answers, day)["questions.current_pay"]; got != want {
			t.Errorf("on %s: %q, want %q", day, got, want)
		}
	}
}

func TestMayKeep(t *testing.T) {
	t.Parallel()
	answers := parsed(t, `work_rights:
  visa_expiry: "2028-01-01"
consents:
  privacy_statement: always_ask
declarations:
  answers_true: "Yes"
diversity:
  veteran: "No"
questions:
  drivers_licence: "Yes"
  start_date: always_ask
  relatives_at_company: "No"
`)
	for key, want := range map[string]bool{
		"work_rights.visa_expiry":           true,
		"questions.current_pay":             false, // no choice yet
		"declarations.criminal_convictions": false,
		"consents.privacy_statement":        false,
		"declarations.answers_true":         false, // always asked on the form
		"questions.relatives_at_company":    false,
		"diversity.veteran":                 true,
		"diversity.disability":              false,
		"consents.marketing_opt_ins":        false,
		"questions.drivers_licence":         true,
		"questions.notice":                  true,
		"questions.start_date":              false,
	} {
		if got := answers.MayKeep(key); got != want {
			t.Errorf("MayKeep(%s) = %v, want %v", key, got, want)
		}
	}
}
