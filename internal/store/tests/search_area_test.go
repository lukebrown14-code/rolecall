package store_test

import (
	"reflect"
	"testing"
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
