package upgrade_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv/upgrade"
)

// The breaks a review found that the comparison once let pass, each done again. It has to
// fail now, and to name what was lost.

const fernleaf = "jobs/Reliability/fernleaf-mills-reliability-engineer-2026-11-01"

func TestComparisonNamesWhatOnceWentUnnoticed(t *testing.T) {
	t.Parallel()
	const answers = "UPDATE profile_sections SET content=replace(content,'identity:','identity_:') WHERE document='form-answers.yml'"
	for name, c := range map[string]struct {
		workspace string
		damage    func(t *testing.T, root string)
		want      []string
	}{
		"sent manifest not indexed": {
			fullFiles,
			sql("DELETE FROM application_sent_files WHERE path LIKE '%/sent/manifest.yml'"),
			[]string{"V1 does not show sentat/" + fernleaf, "V1 does not show manifest/" + fernleaf + "/application_id", "table application_sent_files: the import did not make"},
		},
		"identity answers not read": {
			fullDatabase, sql(answers),
			[]string{"V1 does not show answer/identity/legal_first", "V1 does not show answer/identity/pronouns"},
		},
		"identity answers not read after an import": {
			fullFiles, sql(answers), []string{"V1 does not show answer/identity/legal_first"},
		},
		"a file named like the database emptied": {
			fullDatabase, emptied("certificates/rolecall.sqlite-award.pdf"),
			[]string{"file certificates/rolecall.sqlite-award.pdf: changed"},
		},
		"the import allows a guardrail": {
			fullFiles,
			sql(`INSERT INTO preferences VALUES('ai_guardrails','{"profile":"allow"}')`),
			[]string{`V1 shows guardrail/profile as "allow", was "ask"`, `table preferences: the import made ["ai_guardrails"]`},
		},
		"the import invents a deleted item": {
			fullFiles,
			sql("INSERT INTO deleted_items VALUES(1,'cv','invented',x'7b7d','Harness','2026-01-01T00:00:00Z')"),
			[]string{"V1 shows deleted/1", "table deleted_items: the import made 1 rows"},
		},
		"the recovery folder removed": {
			fullFiles,
			func(t *testing.T, root string) { remove(t, root, ".rolecall-original") },
			[]string{"file .rolecall-original/: missing", "file .rolecall-original/" + fernleaf + "/meta.yml: missing"},
		},
		"the recovery folder with an extra file": {
			fullFiles, created(".rolecall-original/invented.txt"), []string{"file .rolecall-original/invented.txt: added"},
		},
		"a recovery copy altered": {
			fullFiles, emptied(".rolecall-original/" + fernleaf + "/meta.yml"),
			[]string{"file .rolecall-original/" + fernleaf + "/meta.yml: not the copy"},
		},
		"the recovery folder a database Workspace is given holds a file": {
			"without its recovery folder", created(".rolecall-original/invented.txt"),
			[]string{"file .rolecall-original/invented.txt: added"},
		},
		"the first-open notice missing": {
			fullDatabase, sql("DELETE FROM preferences WHERE name LIKE 'first_open_backup%'"),
			[]string{"first-open notice: no preference first_open_backup"},
		},
		"the database not marked": {
			fullFiles, sql("PRAGMA application_id=0"), []string{"first-open notice: the database's application_id names none"},
		},
		"the notice names a backup that is not there": {
			fullDatabase,
			sql(`UPDATE preferences SET value='{"backup":"/nowhere/w-backup-1"}' WHERE name LIKE 'first_open_backup%'`),
			[]string{"first-open notice: no backup where it says"},
		},
		"a sent file moved to another Application": {
			fullFiles,
			sql("UPDATE application_sent_files SET application_id=(SELECT id FROM applications WHERE company='Grevillea Foods')"),
			[]string{"table application_sent_files: the import did not make"},
		},
		"a date the file does not give": {
			fullFiles,
			sql("UPDATE applications SET followed_up='1' WHERE company='Grevillea Foods'"),
			[]string{`table applications: the import made ["jobs/Reliability/grevillea-foods-maintenance-planner-2026-11-04","followed_up"]`},
		},
		"a version left pending": {
			fullFiles, sql("UPDATE document_versions SET pending=1 WHERE name='resume.md'"), []string{"table document_versions: the import made"},
		},
		"a PDF that forgets its draft": {
			fullFiles, sql("UPDATE document_versions SET source=x'00' WHERE name LIKE 'out/%'"), []string{"names the wrong draft"},
		},
		"a version dated long ago": {
			fullFiles,
			sql("UPDATE document_versions SET recorded='0001-01-01T00:00:00Z' WHERE name='resume.md'"),
			[]string{"V1 shows history/" + fernleaf + "/resume.md"},
		},
		"two long values that differ late": {
			"without its recovery folder",
			sql("UPDATE profile_sections SET content=content||'.' WHERE document='master-profile.md' AND position=(SELECT max(position) FROM profile_sections WHERE document='master-profile.md')"),
			[]string{"V1 shows profile/master-profile.md as ", " bytes, first differing at byte "},
		},
		"a submission no longer waiting": {
			fullDatabase, sql("UPDATE browser_submissions SET state='prepared' WHERE state='verify'"), []string{"V1 shows submission/"},
		},
		"a Status that is no longer the last one recorded": {
			fullDatabase,
			sql("UPDATE status_history SET status='Lead' WHERE status='Rejected'"),
			[]string{"V1 shows status/", `as "Lead", was "Rejected"`},
		},
		"a current attached resume made to look stale": {
			fullFiles,
			sql("UPDATE document_versions SET source=x'' WHERE name='attached/resume.pdf'"),
			[]string{"attachment/" + fernleaf + `/resume as "stale", was "ready"`, "attached/resume.pdf names the wrong draft"},
		},
		"the notice names another backup, with a broken database": {
			fullDatabase, noticeElsewhere, []string{"not the backup that is restored", "FirstOpenBackup gives"},
		},
		"a Track numbered past the next one": {
			fullFiles, sql("UPDATE tracks SET position=2 WHERE position=1"),
			[]string{`table tracks: the import did not make ["Lubrication","1"]`},
		},
		"a contact numbered apart": {
			fullFiles, sql("UPDATE application_contacts SET position=9 WHERE position=1"), []string{"table application_contacts: the import made"},
		},
		"a Status numbered apart": {
			fullFiles, sql("UPDATE status_history SET seq=seq+9 WHERE seq=(SELECT max(seq) FROM status_history)"),
			[]string{"table status_history: the import made"},
		},
		"a role family numbered apart": {
			fullFiles, sql("UPDATE target_roles SET position=9 WHERE position=1"), []string{"table target_roles: the import made"},
		},
		"a role title numbered apart": {
			fullFiles, sql("UPDATE role_aliases SET position=9 WHERE position=1"), []string{"table role_aliases: the import made"},
		},
		"a Source numbered apart": {
			fullFiles, sql("UPDATE setting_items SET position=9 WHERE preference='sources' AND position=1"),
			[]string{"table setting_items: the import made"},
		},
		"a Profile section numbered apart": {
			fullFiles, sql("UPDATE profile_sections SET position=99 WHERE document='master-profile.md' AND position=(SELECT max(position) FROM profile_sections WHERE document='master-profile.md')"),
			[]string{"table profile_sections: the import made"},
		},
		"a deleted CV that comes back empty": {
			fullDatabase, sql("UPDATE deleted_items SET snapshot=cast(json_set(cast(snapshot AS text),'$.text.data','') AS blob) WHERE kind='cv'"),
			[]string{`restoring the deleted cv "short": short.md came back with 0 bytes`},
		},
		"the digests of a prepared submission swapped": {
			fullDatabase, sql("UPDATE browser_submissions SET resume=letter,letter=resume WHERE letter IS NOT NULL"),
			[]string{"the submission of jobs/Reliability/coolibah", "cannot go on"},
		},
		"the reason an ad was skipped emptied": {
			fullDatabase, sql("UPDATE skipped_ads SET reason=''"), []string{"V1 does not show skip/Reliability/", "too junior"},
		},
		"the title of a skipped ad emptied": {
			fullLast, sql("UPDATE skipped_ads SET title=''"),
			[]string{"V1 shows skip/Reliability/", "V1 shows skip listed/Reliability/", "Junior Fitter", "table skipped_ads ["},
		},
		"a title given to an ad skipped before titles were kept": {
			fullDatabase, sql("UPDATE skipped_ads SET title='invented'"),
			[]string{"V1 shows skip/Reliability/", "invented", "table skipped_ads ["},
		},
		"a Source's confirmation removed": {
			fullLast, sql("DELETE FROM preferences WHERE name='source_confirmations'"), []string{"V1 does not show source confirmed/example jobs"},
		},
		"what a Sweep read of a board removed": {
			fullLast, sql("DELETE FROM preferences WHERE name='source_reads'"), []string{"V1 does not show board read/greenhouse/examplemills"},
		},
		"a deleted Source that comes back changed": {
			fullLast, sql("UPDATE deleted_items SET snapshot=CAST(replace(snapshot,'pumps','valves') AS BLOB) WHERE kind='source'"),
			[]string{`restoring the deleted source "Old Board"`},
		},
		"a deleted Track that forgets its skipped ad": {
			fullLast, sql("UPDATE deleted_items SET snapshot=CAST(json_remove(CAST(snapshot AS TEXT),'$.skips') AS BLOB) WHERE kind='track'"),
			[]string{`restoring the deleted track "Scratch"`},
		},
		"a version dated in the near future": {
			fullFiles,
			sql("UPDATE document_versions SET recorded=strftime('%Y-%m-%dT%H:%M:%SZ','now','+23 hours') WHERE name='resume.md'"),
			[]string{"V1 shows history/" + fernleaf + "/resume.md"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			u := upgradedOnce(t, c.workspace)
			root := damaged(t, u)
			c.damage(t, root)
			differences := upgrade.Differences(u.original, root, u.upgrade)
			for _, want := range c.want {
				requireNamed(t, differences, want)
			}
		})
	}
}

func sql(statement string) func(*testing.T, string) {
	return func(t *testing.T, root string) { write(t, root, statement) }
}

func emptied(name string) func(*testing.T, string) {
	return func(t *testing.T, root string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			t.Fatalf("%s is not there to empty: %v", name, err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func created(name string) func(*testing.T, string) {
	return func(t *testing.T, root string) {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func remove(t *testing.T, root, name string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}
}

// A record file, key or text the reader does not know stops the comparison, so that an
// importer cannot drop it unnoticed.
func TestReaderRefusesWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	meta, answers := fernleaf+"/meta.yml", "profile/form-answers.yml"
	for name, c := range map[string]struct {
		file, old, new, want string
	}{
		"a contact's phone":             {meta, `role: "Recruiter",`, `role: "Recruiter", phone: "1",`, `unknown key "phone"`},
		"a key of meta.yml":             {meta, "title:", "referrer: Sam\ntitle:", `unknown key "referrer"`},
		"a key of a Status":             {meta, "status: Lead,", "status: Lead, by: Sam,", `unknown key "by"`},
		"a key of the next step":        {meta, "next_step: {", "next_step: {where: here, ", `unknown key "where"`},
		"text after a quoted value":     {meta, `"Reliability Engineer"`, `"Reliability Engineer" II`, "text after the value"},
		"text after a map":              {meta, `sam"}`, `sam"} and Jo`, "text after the map"},
		"a key given twice":             {meta, "title:", "company: Other\ntitle:", "given twice"},
		"a form answer":                 {answers, "legal_first: Alex", "legal_first: Alex, nickname: A", "unknown answer identity.nickname"},
		"a form answers key":            {answers, "unknown_policy:", "notes: hello\nunknown_policy:", `unknown key "notes"`},
		"a setting":                     {"workspace.json", `"tracks"`, `"later": 1, "tracks"`, `unknown key "later"`},
		"text after the settings":       {"workspace.json", "\n}", "\n} more", "workspace.json"},
		"a key of the sent manifest":    {fernleaf + "/sent/manifest.yml", "files:", "courier: x\nfiles:", `unknown key "courier"`},
		"a key of a manifest's file":    {fernleaf + "/sent/manifest.yml", "bytes: 28}", "bytes: 28, pages: 1}", `unknown key "pages"`},
		"a record file":                 {fernleaf + "/references.md", "", "Sam\n", "a record file the reader does not know"},
		"a Profile record":              {"profile/achievements.md", "", "# Won\n", "a record file the reader does not know"},
		"a file beside the CVs":         {"cv/notes.txt", "", "x", "a record file the reader does not know"},
		"text after the role catalogue": {"jobs/roles.json", "\n}", "\n} more", "jobs/roles.json"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := collected()[fullFiles](t)
			path := filepath.Join(root, filepath.FromSlash(c.file))
			data := []byte{}
			if c.old != "" {
				var err error
				if data, err = os.ReadFile(path); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(data), c.old) {
					t.Fatalf("%s has no %q", c.file, c.old)
				}
			}
			if err := os.WriteFile(path, []byte(strings.Replace(string(data), c.old, c.new, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := upgrade.Unreadable(root); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// noticeElsewhere points the first-open notice at a copy of the Workspace's files whose
// database is broken.
func noticeElsewhere(t *testing.T, root string) {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other-backup-1")
	copyFolder(t, root, other)
	if err := os.WriteFile(filepath.Join(other, "rolecall.sqlite"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(map[string]string{"backup": other})
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "UPDATE preferences SET value='"+strings.ReplaceAll(string(record), "'", "''")+"' WHERE name LIKE 'first_open_backup%'")
}
