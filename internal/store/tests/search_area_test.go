package store_test

import (
	"reflect"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestSetSearchAreaKeepsOtherSettings(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["SWE"],"search_area":{"places":["Old"],"remote":"no"},"sources":[{"name":"a","type":"manual"}]}`)
	if err := s.SetSearchArea([]string{"Australia", "APAC"}, "anywhere"); err != nil {
		t.Fatal(err)
	}
	ws, _ := s.Settings()
	if !reflect.DeepEqual(ws.Places, []string{"Australia", "APAC"}) || ws.Remote != "anywhere" {
		t.Fatalf("settings = %+v", ws)
	}
	if !reflect.DeepEqual(ws.Tracks, []string{"SWE"}) || ws.Sources != 1 {
		t.Fatalf("the other settings changed: %+v", ws)
	}
}

func TestSetSearchAreaRefusesABadRemote(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"search_area":{"places":["Old"],"remote":"no"}}`)
	if err := s.SetSearchArea([]string{"A"}, "maybe"); err == nil {
		t.Fatal("accepted bad remote")
	}
	if ws, _ := s.Settings(); !reflect.DeepEqual(ws.Places, []string{"Old"}) || ws.Remote != "no" {
		t.Fatalf("a refused write changed the area: %+v", ws)
	}
}

const preferredArea = `{"tracks":["SWE"],"search_area":{"places":["Sydney","Melbourne"],"remote":"no","preferred_place":"Sydney"}}`

func TestSetPreferredPlace(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"search_area":{"places":["Sydney","Melbourne"],"remote":"no"}}`)
	for _, place := range []string{"Melbourne", ""} {
		if err := s.SetPreferredPlace(place); err != nil {
			t.Fatal(err)
		}
		ws, _ := s.Settings()
		if ws.PreferredPlace != place || ws.Remote != "no" || !reflect.DeepEqual(ws.Places, []string{"Sydney", "Melbourne"}) {
			t.Fatalf("after %q: %+v", place, ws)
		}
	}
	if err := s.SetPreferredPlace("Perth"); err == nil {
		t.Fatal("accepted a place that is not one of the Places")
	}
}

func TestSearchAreaWritesKeepThePreferredPlaceUntilItIsRemoved(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, preferredArea)
	want := func(step, preferred string) {
		t.Helper()
		if ws, _ := s.Settings(); ws.PreferredPlace != preferred {
			t.Fatalf("%s: preferred place = %q, want %q", step, ws.PreferredPlace, preferred)
		}
	}
	if err := s.SetSearchArea([]string{"Sydney", "Perth"}, "anywhere"); err != nil {
		t.Fatal(err)
	}
	want("changing places and remote", "Sydney")
	global, err := s.SearchPreferences("")
	if err != nil {
		t.Fatal(err)
	}
	save := func(places ...string) {
		t.Helper()
		patch := store.SearchPreferenceValues{Location: &store.SearchArea{Places: places, Remote: "no"}}
		if err := s.SaveSearchPreferences("", global.Revision, patch, nil); err != nil {
			t.Fatal(err)
		}
		if global, err = s.SearchPreferences(""); err != nil {
			t.Fatal(err)
		}
	}
	save("Sydney")
	want("saving the Workspace location preference", "Sydney")
	save("Perth")
	want("removing the place through preferences", "")

	s = settingsStore(t, preferredArea)
	if err := s.SetSearchArea([]string{"Melbourne"}, "no"); err != nil {
		t.Fatal(err)
	}
	want("removing the place", "")
	if err := s.SetSearchArea([]string{"Sydney", "Melbourne"}, "no"); err != nil {
		t.Fatal(err)
	}
	want("adding it back", "")
}

func TestPlaceMatcherWholeWords(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		place, location string
		want            bool
	}{
		{"Sydney", "Sydney, NSW", true},
		{"sydney", "Hybrid - SYDNEY", true},
		{"Sydney", "North Sydney (CBD)", true},
		{"Sydney", "Sydneyham", false},
		{"York", "Yorkshire", false},
		{"Zür", "Zürich", false},
		{"New South Wales", "Albury, new south wales", true},
		{"Sydney", "", false},
		{"", "Sydney", false},
	} {
		if got := store.PlaceMatcher(c.place)(c.location); got != c.want {
			t.Errorf("PlaceMatcher(%q)(%q) = %v, want %v", c.place, c.location, got, c.want)
		}
	}
}

func TestSearchAreaAcceptsInCountry(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"search_area":{"places":["Old"],"remote":"no"}}`)
	if err := s.SetSearchArea([]string{"Melbourne"}, store.RemoteInCountry); err != nil {
		t.Fatal(err)
	}
	if ws, _ := s.Settings(); ws.Remote != "in-country" {
		t.Fatalf("remote = %q", ws.Remote)
	}
	// The preferred place and in-country are kept together, whichever is written last.
	if err := s.SetPreferredPlace("Melbourne"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSearchArea([]string{"Melbourne", "Perth"}, store.RemoteInCountry); err != nil {
		t.Fatal(err)
	}
	if ws, _ := s.Settings(); ws.Remote != "in-country" || ws.PreferredPlace != "Melbourne" {
		t.Fatalf("settings = %+v", ws)
	}
	patch := store.SearchPreferenceValues{Location: &store.SearchArea{Places: []string{"Melbourne"}, Remote: "in-country"}}
	if err := patch.Validate(nil); err != nil {
		t.Fatal(err)
	}
}
