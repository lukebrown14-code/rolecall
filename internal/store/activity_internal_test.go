package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The activity log is the Owner's record, so a backup keeps it and a restore brings it
// back, private. A record written while the backup copies files does not fail it: the log
// is not a record the database refers to.
func TestTheActivityLogTravelsWithABackup(t *testing.T) {
	s, _ := sqliteFern(t)
	s.RecordActivity(Activity{Event: "mcp_tool", Source: "capture_lead", Application: "SWE/fern", Outcome: "ok"})
	withBackupCopying(t, func() {
		s.RecordActivity(Activity{Event: "background", Source: "watch", Outcome: "failed", Error: "during the copy"})
	})
	dest := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(dest); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := RestoreBackup(dest, restored); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{dest, restored} {
		path := filepath.Join(root, ActivityFile)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"source":"capture_lead"`) {
			t.Errorf("%s holds %q, want the record made before the backup", path, data)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		// Windows ignores Unix permissions; private files are #533.
		if runtime.GOOS != "windows" && info.Mode().Perm() != privateFileMode {
			t.Errorf("%s mode = %v, want %v", path, info.Mode().Perm(), privateFileMode)
		}
	}
}

// The log stays bounded: once it is full it is kept as one older file and a new one starts.
func TestTheActivityLogIsBounded(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	a := Activity{Event: "background", Source: "watch", Outcome: "failed", Error: strings.Repeat("x", activityErrorLimit)}
	for range 3 * activityLimit / activityErrorLimit {
		s.RecordActivity(a)
	}
	var total int64
	for _, name := range []string{ActivityFile, activityKept} {
		info, err := os.Stat(filepath.Join(s.root, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > activityLimit {
			t.Errorf("%s is %d bytes, want at most %d", name, info.Size(), activityLimit)
		}
		total += info.Size()
	}
	if total < activityLimit {
		t.Errorf("the log and its older file hold %d bytes, want the latest records kept", total)
	}
}

// An error keeps an address's host only, and stays one short line.
func TestActivityErrorsKeepOnlyHosts(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"Get \"https://jobs.example.test/apply?token=s3cret\": timeout": `Get "https://jobs.example.test": timeout`,
		"two\nlines":                     "two lines",
		strings.Repeat("y", 400):         strings.Repeat("y", activityErrorLimit) + "…",
		"no address here: jobs/SWE/fern": "no address here: jobs/SWE/fern",
	} {
		if got := activityError(text); got != want {
			t.Errorf("activityError(%q) = %q, want %q", text, got, want)
		}
	}
}

// A commit poll that fails is recorded once, not on every tick, until it recovers or fails
// another way; a commit it then sees still refreshes the pages.
func TestAFailingCommitPollIsRecordedOncePerFailure(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	results := []error{errors.New("disk I/O error"), errors.New("disk I/O error"), nil, errors.New("database is locked")}
	version := func() (int64, error) {
		if len(results) == 0 {
			return 2, nil
		}
		err := results[0]
		results = results[1:]
		return 1, err
	}
	done := make(chan struct{})
	refreshed := make(chan struct{}, 1)
	go s.pollCommits(done, time.Millisecond, 1, version, func() {
		select {
		case refreshed <- struct{}{}:
		default:
		}
	})
	<-refreshed
	close(done)
	data, err := os.ReadFile(filepath.Join(s.root, ActivityFile))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "disk I/O error") || !strings.Contains(lines[1], "database is locked") ||
		!strings.Contains(lines[0], `"source":"commit_watch"`) {
		t.Fatalf("activity =\n%s\nwant one record for each kind of failure", data)
	}
}

// A record never waits for the Workspace lock, so logging cannot hold up, or be held up
// by, a writer in this process or another.
func TestARecordDoesNotWaitForTheWorkspaceLock(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	other, err := OpenWorkspace(s.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	err = other.exclusively(func(*Store) error {
		done := make(chan struct{})
		go func() {
			s.RecordActivity(Activity{Event: "background", Source: "watch", Outcome: "failed"})
			close(done)
		}()
		select {
		case <-done:
			return nil
		case <-time.After(5 * time.Second):
			return errors.New("the record waited for the Workspace lock")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A record lists each host once, sorted, and at most activityHostLimit of them.
func TestActivityHostsAreSortedAndBounded(t *testing.T) {
	t.Parallel()
	if got := activityHosts([]string{"b.test", "a.test", "b.test"}); strings.Join(got, " ") != "a.test b.test" {
		t.Errorf("activityHosts = %q", got)
	}
	var many []string
	for i := range activityHostLimit + 5 {
		many = append(many, fmt.Sprintf("h%03d.test", i))
	}
	got := activityHosts(many)
	if len(got) != activityHostLimit+1 || got[activityHostLimit] != "(5 more)" {
		t.Errorf("activityHosts kept %d, last %q", len(got), got[len(got)-1])
	}
}
