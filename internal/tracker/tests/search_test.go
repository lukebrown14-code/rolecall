package tracker_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func contact(name, email string) func(*store.Application) {
	return func(a *store.Application) { a.Contacts = []store.Contact{{Name: name, Email: email}} }
}

// The closest match comes first: a name, then the Owner's notes, then the ad.
func TestSearchRanksNamesThenNotesThenAds(t *testing.T) {
	t.Parallel()
	company := func(name string) func(*store.Application) { return func(a *store.Application) { a.Company = name } }
	entries := tracker.Entries([]store.Application{
		role("in-the-ad", store.StatusLead, "2026-06-01", company("Alder")),
		role("noted", store.StatusRejected, "2026-06-01", company("Birch")),
		role("person", store.StatusApplied, "2026-06-01", company("Cedar"), contact("Rivéra Sam", "sam@example.test")),
		role("named", store.StatusLead, "2026-06-01", company("Rivera Works")),
		role("other", store.StatusLead, "2026-06-01", company("Dune")),
	}, nil, env)
	asked := 0
	notes := func(e tracker.Entry) string {
		if filepath.Base(e.App.Folder) == "noted" {
			return "Spoke to Rivera about the team."
		}
		return ""
	}
	ad := func(e tracker.Entry) string {
		asked++
		if filepath.Base(e.App.Folder) == "in-the-ad" {
			return "You will work at Rivera house."
		}
		return ""
	}
	got := tracker.Search(entries, tracker.Words("RIVERA"), notes, ad)
	var order, labels []string
	for _, m := range got {
		order, labels = append(order, filepath.Base(m.Entry.App.Folder)), append(labels, m.Label)
	}
	if want := []string{"named", "person", "noted", "in-the-ad"}; !slices.Equal(order, want) {
		t.Errorf("found %v, want %v", order, want)
	}
	if want := []string{"", "Person", "Your note", "The ad"}; !slices.Equal(labels, want) {
		t.Errorf("labelled %v, want %v", labels, want)
	}
	if asked != 2 {
		t.Errorf("read %d ads, want only those of the two with the word nowhere else", asked)
	}
	if !got[1].ByName || got[2].ByName {
		t.Error("a person is not found by name, or a note is")
	}
	if text := got[2].Text; !slices.ContainsFunc(text, func(p tracker.Piece) bool { return p.Hit && strings.EqualFold(p.Text, "rivera") }) {
		t.Errorf("the note's excerpt does not mark the word: %v", text)
	}
	// Every word has to be somewhere, in any order and in any part.
	if got := tracker.Search(entries, tracker.Words("team birch"), notes, ad); len(got) != 1 || got[0].ByName {
		t.Errorf("two words in two parts found %d", len(got))
	}
	if got := tracker.Search(entries, tracker.Words("birch nowhere"), notes, ad); len(got) != 0 {
		t.Errorf("a word that is nowhere found %d", len(got))
	}
	if got := tracker.Search(entries, nil, notes, ad); got != nil {
		t.Error("no words found something")
	}
}
