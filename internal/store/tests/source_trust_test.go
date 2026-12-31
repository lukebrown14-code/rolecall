package store_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func trustWorkspace(t *testing.T) (*store.Store, store.RegistrySource) {
	t.Helper()
	root := t.TempDir()
	writeWorkspaceJSON(t, root,
		`{"tracks":["SWE"],"sources":[{"name":"Board","type":"browser","url":"https://a.example.test","later":{"kept":1}}]}`)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, store.RegistrySource{Source: store.Source{Name: "Board", Type: store.SourceBrowser, URL: "https://a.example.test"}}
}

func TestOnlyTheOwnersStoreConfirmsASource(t *testing.T) {
	s, board := trustWorkspace(t)
	for name, client := range map[string]*store.Store{"AsHarness": s.AsHarness(), "KeepingPrevious": s.KeepingPrevious(func(string) {})} {
		if err := client.ConfirmSource(board, time.Now()); !errors.Is(err, store.ErrConfirmNotOwner) {
			t.Errorf("%s confirmed: %v", name, err)
		}
		if err := client.UnconfirmSource("Board"); !errors.Is(err, store.ErrConfirmNotOwner) {
			t.Errorf("%s took a confirmation back: %v", name, err)
		}
	}
	if got, err := s.SourceConfirmations(); err != nil || len(got) != 0 {
		t.Errorf("confirmations = %v, %v", got, err)
	}
	api := store.RegistrySource{Source: store.Source{Name: "Board", Type: store.SourceAPI}}
	moved := board
	moved.URL = "https://b.example.test"
	for _, src := range []store.RegistrySource{api, moved} {
		if err := s.ConfirmSource(src, time.Now()); !errors.Is(err, store.ErrNotConfirmable) {
			t.Errorf("confirmed %+v: %v", src, err)
		}
	}
}

// A confirmation and the last searches are the Workspace's, so a backup brings them back.
// Neither changes the settings, whose revision open forms hold.
func TestAConfirmationSurvivesBackupAndRestore(t *testing.T) {
	s, board := trustWorkspace(t)
	before, err := s.WorkspaceRevision()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ConfirmSource(board, time.Now()); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := s.RecordBoardReads(map[string]map[string]store.BoardRead{"lever": {"acme": {At: at, SucceededAt: at, Found: 3}}}); err != nil {
		t.Fatal(err)
	}
	if after, err := s.WorkspaceRevision(); err != nil || after != before {
		t.Errorf("the settings revision changed: %v", err)
	}
	backup, restored := filepath.Join(t.TempDir(), "backup"), filepath.Join(t.TempDir(), "restored")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	again, err := store.OpenWorkspace(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = again.Close() }()
	want, _ := s.SourceConfirmations()
	if got, err := again.SourceConfirmations(); err != nil || len(got) != 1 || got["board"] != want["board"] {
		t.Errorf("confirmations = %+v, %v; want %+v", got, err, want)
	}
	if got, err := again.BoardReads(); err != nil || got["lever"]["acme"].Found != 3 {
		t.Errorf("reads = %+v, %v", got, err)
	}
}

func TestAFailedReadKeepsTheLastSuccess(t *testing.T) {
	s, _ := trustWorkspace(t)
	first := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	record := func(read store.BoardRead) store.BoardRead {
		t.Helper()
		if err := s.RecordBoardReads(map[string]map[string]store.BoardRead{"lever": {"acme": read}}); err != nil {
			t.Fatal(err)
		}
		reads, err := s.BoardReads()
		if err != nil {
			t.Fatal(err)
		}
		return reads["lever"]["acme"]
	}
	record(store.BoardRead{At: first, SucceededAt: first, Found: 7})
	later := first.Add(24 * time.Hour)
	got := record(store.BoardRead{At: later, Problem: "HTTP Error 500"})
	if !got.At.Equal(later) || !got.SucceededAt.Equal(first) || got.Found != 7 || got.Problem == "" {
		t.Errorf("after a failure = %+v", got)
	}
}
