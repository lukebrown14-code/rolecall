package screens_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestReminderSettings(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	says(t, s.get("/settings?page=reminders"), "Interviews", "Assessments", "Deadlines", "Follow-ups", "Off")
	for _, kind := range []string{"interview", "assessment", "deadline", "follow_up"} {
		key := kind + "_alert"
		save := func(value string) string {
			return s.post("/settings/config", url.Values{"key": {key}, "value": {value}})
		}
		says(t, save("15"), "15 minutes before")
		says(t, save("-1"), "Choose a reminder time")
		if !strings.Contains(s.configText(), key+` = "15"`) {
			t.Fatal(s.configText())
		}
	}
}

func TestReminderChanges(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	ws := migratedStore(t, root)
	now := time.Date(2026, 12, 22, 9, 40, 0, 0, time.FixedZone("local", 11*3600))
	cfg := config.Config{InterviewAlert: "15", AssessmentAlert: "0", FollowUpDays: 14}
	var readErr error
	path := filepath.Join(t.TempDir(), "config.toml")
	start := func() *run {
		return startWithStore(t, ws, screens.WithClock(func() time.Time { return now }), screens.WithMachine(screens.Machine{Path: path, Read: func() (config.Config, error) { return cfg, readErr }}))
	}
	r := start()
	var calls []string
	notify := func(text string) error { calls = append(calls, text); return errors.New("denied") }
	check := func(minutes, want int) {
		t.Helper()
		now = now.Add(time.Duration(minutes) * time.Minute)
		r.server.CheckReminders(context.Background(), notify)
		if len(calls) != want {
			t.Fatalf("%v: got %v, want %d alerts", now, calls, want)
		}
	}
	save := func(e store.ApplicationEvent, details store.EventDetails) store.ApplicationEvent {
		next, err := ws.SaveApplicationEvent(restartID, e.ID, e.Revision, details)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	d := store.EventDetails{Kind: "interview", Title: "Private round", At: "2026-12-22T10:00"}
	e := save(store.ApplicationEvent{}, d)
	check(1, 0)
	d.At = "2026-12-22T10:05"
	e = save(e, d)
	check(4, 0)
	check(5, 1)
	check(0, 1)
	if calls[0] != "Interview reminder. Open Rolecall for details." {
		t.Fatalf("notification wording = %q, want today's exact reminder wording", calls[0])
	}
	says(t, signedInMover(t, r, root).get("/reminders"), "Desktop notification unavailable", "Interview", "Fern Systems")
	says(t, signedInMover(t, r, root).get("/leads?app=SWE%2Ffern&tab=interviews"), "Private round", "10:05")
	cfg.InterviewAlert = "0"
	check(15, 1)
	d.At = "2026-12-22T10:10"
	e = save(e, d)
	check(5, 2)
	d.At = ""
	save(e, d)
	assessment := store.EventDetails{Kind: "assessment", Title: "Take home", Deadline: "2026-12-22T10:15"}
	save(store.ApplicationEvent{}, assessment)
	check(5, 3)
	assessment.Deadline = "2026-12-22T10:17"
	save(store.ApplicationEvent{}, assessment)
	r = start()
	check(5, 3)
	says(t, signedInMover(t, r, root).get("/reminders"), "Assessment", "Fern Systems", "10:15", "10:17", "tab=interviews")
	// A config.toml that names no Workspace, as when --dir does, still has its alerts.
	at := now.Add(time.Hour)
	save(store.ApplicationEvent{}, store.EventDetails{Kind: "interview", Title: "Private round", At: at.Format(store.NextStepDateTimeLayout)})
	readErr = config.ErrNoWorkspace
	check(60, 4)
	// Switching every alert off empties the list as well.
	cfg = config.Config{}
	check(0, 4)
	if out := signedInMover(t, r, root).get("/reminders"); strings.Contains(out, "Fern Systems") {
		t.Errorf("reminders are off, and the app still lists them: %s", out)
	}
	if strings.Contains(strings.Join(calls, " "), "Private") {
		t.Fatal("private title in alert")
	}
}

// A notification is another program's window. One that falls due behind an Editor question is not
// counted as sent: it shows once the question has gone, however long that took.
func TestAReminderWaitsForTheEditorQuestion(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := restartWorkspace(t)
	importWorkspace(t, root)
	ws := migratedStore(t, root)
	if _, err := ws.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{
		Kind: "interview", Title: "Synthetic interview", At: "2026-12-22T10:00",
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	cfg := config.Config{InterviewAlert: "0", Editor: "code"}
	h := newWaitingHost()
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	r := startWithStore(t, ws, screens.WithClock(func() time.Time { return now }), screens.WithHost(h), screens.WithExternal(e.external()),
		screens.WithMachine(screens.Machine{Path: filepath.Join(t.TempDir(), "config.toml"), Read: func() (config.Config, error) { return cfg, nil }}))
	m := signedInMover(t, r, root)
	shown := 0
	check := func(want int, when string) {
		t.Helper()
		r.server.CheckReminders(t.Context(), func(string) error {
			// A program that does nothing stands in for the notification command.
			err := process.Capture(t.Context(), time.Minute, process.Job{Name: program, Args: []string{"-test.run=^$"}}).Err
			if err == nil {
				shown++
			}
			return err
		})
		if shown != want {
			t.Fatalf("%s: %d reminders shown, want %d", when, shown, want)
		}
	}
	answer := askEditor(t, r, m.token, m.cookie, h)
	now = now.Add(time.Hour)
	check(0, "behind the question")
	now = now.Add(5 * time.Minute)
	check(0, "still behind it")
	page := m.get("/reminders")
	says(t, page, "Interview", "Fern Systems")
	if strings.Contains(page, "Desktop notification unavailable") {
		t.Error("a reminder that waits is listed as one that could not be shown")
	}
	answer()
	check(1, "after the question")
	check(1, "a second look")
}

func TestWorkspaceSwitchDoesNotWaitForReminderCommand(t *testing.T) {
	t.Parallel()
	firstRoot := restartWorkspace(t)
	importWorkspace(t, firstRoot)
	first := openProduction(t, firstRoot)
	at := "2026-12-22T10:00"
	if _, err := first.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{Kind: "interview", Title: "Synthetic interview", At: at}); err != nil {
		t.Fatal(err)
	}
	secondRoot := restartWorkspace(t)
	second := openProduction(t, secondRoot)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	r := startWithStore(t, first, screens.WithClock(func() time.Time { return now }), screens.WithMachine(screens.Machine{
		Path: filepath.Join(t.TempDir(), "config.toml"),
		Read: func() (config.Config, error) { return config.Config{InterviewAlert: "0"}, nil },
	}))

	entered, release := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo) // before the server closes, which would wait for it
	checked := make(chan struct{})
	go func() {
		r.server.CheckReminders(context.Background(), func(string) error {
			close(entered)
			<-release
			return nil
		})
		close(checked)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("reminder check did not reach the system command")
	}

	switched := make(chan error, 1)
	switching := make(chan struct{})
	go func() {
		close(switching)
		switched <- r.server.SwitchWorkspace(second)
	}()
	<-switching
	select {
	case err := <-switched:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Workspace switch waited for the notification command")
	}
	if got := r.server.WorkspaceRoot(); got != secondRoot {
		t.Fatalf("active Workspace = %q, want %q", got, secondRoot)
	}
	letGo()
	select {
	case <-checked:
	case <-time.After(time.Second):
		t.Fatal("reminder command did not finish after release")
	}
}

func TestCancelledReminderCheckLeavesUnsentRemindersUnclaimed(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	workspace := openProduction(t, root)
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for _, title := range []string{"Synthetic round one", "Synthetic round two", "Synthetic round three"} {
		if _, err := workspace.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{
			Kind: "interview", Title: title, At: now.Format(store.NextStepDateTimeLayout),
		}); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(t.TempDir(), "config.toml")
	options := []screens.Option{
		screens.WithClock(func() time.Time { return now }),
		screens.WithMachine(screens.Machine{Path: configPath, Read: func() (config.Config, error) {
			return config.Config{InterviewAlert: "0"}, nil
		}}),
	}
	r := startWithStore(t, workspace, options...)
	ctx, cancel := context.WithCancel(context.Background())
	started, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		r.server.CheckReminders(ctx, func(string) error {
			close(started)
			<-release
			return context.Canceled
		})
		close(finished)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("the first notification command did not start")
	}
	cancel()
	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("cancelled reminder check did not finish")
	}
	r.server.Close()

	reopened := startWithStore(t, openProduction(t, root), options...)
	var sent []string
	reopened.server.CheckReminders(context.Background(), func(body string) error {
		sent = append(sent, body)
		return nil
	})
	if len(sent) != 3 {
		t.Fatalf("notifications after reopening = %v, want all 3 reminders", sent)
	}
}

func TestReminderDates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ label, extra string }{
		{"Deadline", "closes: 2026-12-22\n"},
		{"Follow-up", "  - {status: Applied, at: 2026-12-08, approx: true}\n"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			root := restartWorkspace(t)
			meta := strings.Replace(restartFile(t, root, restartMeta), "posted: 2026-09-04", "posted: 2026-12-07", 1)
			if err := os.WriteFile(filepath.Join(root, restartMeta), []byte(meta+tc.extra), 0600); err != nil {
				t.Fatal(err)
			}
			importWorkspace(t, root)
			ws := migratedStore(t, root)
			now := time.Date(2026, 12, 22, 8, 44, 0, 0, time.FixedZone("local", 11*3600))
			cfg := config.Config{DeadlineAlert: "15", FollowUpAlert: "15", FollowUpDays: 14}
			r := startWithStore(t, ws, screens.WithClock(func() time.Time { return now }), screens.WithMachine(screens.Machine{Path: filepath.Join(t.TempDir(), "config.toml"), Read: func() (config.Config, error) { return cfg, nil }}))
			var calls []string
			notify := func(body string) error { calls = append(calls, body); return nil }
			r.server.CheckReminders(context.Background(), notify)
			if len(calls) != 0 {
				t.Fatal(calls)
			}
			now = now.Add(time.Minute)
			r.server.CheckReminders(context.Background(), notify)
			r.server.CheckReminders(context.Background(), notify)
			if len(calls) != 1 || !strings.Contains(calls[0], tc.label) {
				t.Fatal(calls)
			}
		})
	}
}

func TestReminderTimingChoices(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	ws := openProduction(t, root)
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	_, err := ws.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{Kind: "interview", Title: "Interview", At: "2026-12-22T10:00"})
	if err != nil {
		t.Fatal(err)
	}
	for _, minutes := range []string{"0", "15", "60", "1440", "off", "30"} {
		t.Run(minutes, func(t *testing.T) {
			lead, _ := strconv.Atoi(minutes)
			now := at.Add(-time.Duration(lead) * time.Minute)
			cfg := config.Config{InterviewAlert: minutes}
			run := startIn(t, root, screens.WithClock(func() time.Time { return now }), screens.WithMachine(screens.Machine{Path: filepath.Join(t.TempDir(), "config.toml"), Read: func() (config.Config, error) { return cfg, nil }}))
			called := false
			run.server.CheckReminders(context.Background(), func(string) error { called = true; return nil })
			if called != (minutes != "off" && minutes != "30") {
				t.Fatal("unexpected reminder delivery", called)
			}
		})
	}
}
