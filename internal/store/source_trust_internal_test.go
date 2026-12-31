package store

import (
	"testing"
	"time"
)

// The confirmations are a preference, so they need no upgrade step of their own, and every
// other step leaves them alone.
func TestAConfirmationSurvivesAnUpgrade(t *testing.T) {
	root := currentDatabase(t)
	board := RegistrySource{Source: Source{Name: "Board", Type: SourceBrowser, URL: "https://a.example.test"}}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmSource(board, time.Now()); err != nil {
		t.Fatal(err)
	}
	want, err := s.SourceConfirmations()
	if err != nil || len(want) != 1 {
		t.Fatalf("confirmations = %v, %v", want, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	execAll(t, root, shapeF10a597...)
	if s, err = OpenWorkspace(root); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got, err := s.SourceConfirmations(); err != nil || got["board"] != want["board"] {
		t.Errorf("after the upgrade = %+v, %v; want %+v", got, err, want)
	}
}
