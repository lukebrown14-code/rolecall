package store_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// logged is a Workspace holding one Application past the Search rules' age limit, whose
// status_log went through statuses, and its folder.
func logged(t *testing.T, statuses ...string) (*store.Store, string) {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, "jobs", "SWE", "acme")
	mkdir(t, folder)
	meta := "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\nposted_label: \"Posted 30+ Days Ago\"\nstatus_log:\n"
	for i, status := range statuses {
		meta += fmt.Sprintf("  - {status: %s, at: 2026-09-%02d}\n", status, i+1)
	}
	writeText(t, filepath.Join(folder, "meta.yml"), meta)
	writeText(t, filepath.Join(root, "workspace.json"), `{"search_rules":{"max_posting_age_days":30}}`)
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, folder
}

// No Search rule dismisses an Application that was sent, wherever its Status is now.
func TestTheRulesLeaveWhatWasSent(t *testing.T) {
	for log, sent := range map[string]bool{
		"": false, "Lead": false, "Lead Draft": false, "Lead Dismissed Lead": false, "Lead Draft Lead": false,
		"Lead Applied Lead": true, "Applied Draft": true, "Lead Draft Applied Interviewing Offer Draft": true,
		"Lead Interviewing Lead": true, "Offer Lead": true, "Rejected Lead": true, "Withdrawn Dismissed Lead": true,
	} {
		t.Run(log, func(t *testing.T) {
			s, folder := logged(t, strings.Fields(log)...)
			a, err := s.Rescan(folder)
			if err != nil || a == nil || a.Malformed != nil || a.EverSent() != sent {
				t.Fatalf("Rescan = %+v, %v; want EverSent %v", a, err, sent)
			}
			verdicts, err := s.CheckRules(sweepBlockers, checkDay)
			if err != nil || (len(verdicts) == 1) == sent {
				t.Errorf("CheckRules = %+v, %v; want it listed = %v", verdicts, err, !sent)
			}
			before, _ := os.ReadFile(filepath.Join(folder, "meta.yml"))
			written, err := s.DismissByRule(folder, store.FilterExpired, "30+ days old", checkDay)
			after, _ := os.ReadFile(filepath.Join(folder, "meta.yml"))
			if err != nil || written == sent || (string(before) == string(after)) != sent {
				t.Errorf("DismissByRule = %v, %v, meta.yml = %s", written, err, after)
			}
		})
	}
}

func TestPipelineBuildKeepsSentStage(t *testing.T) {
	for _, tc := range []struct{ from, want string }{{"Shortlisted", "Draft"}, {"Applied", "Applied"}, {"Accepted", "Accepted"}} {
		s, folder := logged(t, tc.from)
		if _, err := s.AppendDraft(folder, time.Now()); err != nil {
			t.Fatal(err)
		}
		a, err := s.Rescan(folder)
		if err != nil || a.Status != tc.want {
			t.Fatalf("after building %s: %v %v", tc.from, a, err)
		}
	}
}

func TestSentStatusMatchesKnownHistory(t *testing.T) {
	for _, status := range store.Statuses {
		want := status != store.StatusLead && status != store.StatusShortlisted &&
			status != store.StatusDraft && status != store.StatusDismissed
		a := store.Application{StatusLog: []store.StatusEntry{{Status: status}, {Status: store.StatusLead}}}
		if store.SentStatus(status) != want || a.EverSent() != want {
			t.Errorf("%s sent = %t, history = %t, want %t", status, store.SentStatus(status), a.EverSent(), want)
		}
	}
}
