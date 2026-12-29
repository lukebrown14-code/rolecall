package store_test

import (
	"reflect"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestSetSearchAreaKeepsOtherSettings(t *testing.T) {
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
	s := settingsStore(t, `{"search_area":{"places":["Old"],"remote":"no"}}`)
	if err := s.SetSearchArea([]string{"A"}, "maybe"); err == nil {
		t.Fatal("accepted bad remote")
	}
	if ws, _ := s.Settings(); !reflect.DeepEqual(ws.Places, []string{"Old"}) || ws.Remote != "no" {
		t.Fatalf("a refused write changed the area: %+v", ws)
	}
}

func TestSearchAreaAcceptsInCountry(t *testing.T) {
	s := settingsStore(t, `{"search_area":{"places":["Old"],"remote":"no"}}`)
	if err := s.SetSearchArea([]string{"Melbourne"}, store.RemoteInCountry); err != nil {
		t.Fatal(err)
	}
	if ws, _ := s.Settings(); ws.Remote != "in-country" {
		t.Fatalf("remote = %q", ws.Remote)
	}
	patch := store.SearchPreferenceValues{Location: &store.SearchArea{Places: []string{"Melbourne"}, Remote: "in-country"}}
	if err := patch.Validate(nil); err != nil {
		t.Fatal(err)
	}
}
