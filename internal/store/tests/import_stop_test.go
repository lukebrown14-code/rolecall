package store_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// What the Owner is shown when one record stops the import of an old Workspace: the file, the
// line if one is at fault, what is wrong and what to do about it.
func TestARecordThatStopsAnImportIsNamedWithWhatToDo(t *testing.T) {
	t.Parallel()
	const (
		meta     = "jobs/SWE/x/meta.yml"
		record   = "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-01-01}\n"
		settings = `{"schema":1,"tracks":["SWE"]}` + "\n"
		again    = "then open the Workspace again"
	)
	with := func(line string) map[string]string { return map[string]string{meta: record + line + "\n"} }
	changed := func(old, new string) map[string]string {
		return map[string]string{meta: strings.Replace(record, old, new, 1)}
	}
	file := func(name, content string) map[string]string { return map[string]string{name: content} }
	// Each case is the files that differ from a good Workspace, the file the message must
	// name with its line, and what else it must say.
	cases := map[string]struct {
		files map[string]string
		links [2]string
		where string
		says  []string
	}{
		"line endings":    {files: changed("\n", "\r\n"), where: meta, says: []string{"LF", "Save it as UTF-8"}},
		"repeated key":    {files: with("title: x"), where: meta + ":7", says: []string{"duplicate key", "Correct that line"}},
		"Status":          {files: changed("Lead", "lead"), where: meta + ":6", says: []string{"unknown Status", "Correct that line"}},
		"Status date":     {files: changed("2026-01-01", "soon"), where: meta + ":6", says: []string{"invalid status timestamp"}},
		"Fit":             {files: with("fit: Excellent"), where: meta + ":7", says: []string{"invalid Fit"}},
		"next step":       {files: with("next_step: {what: a}"), where: meta + ":7", says: []string{"invalid next_step at"}},
		"contacts":        {files: with("contacts:\n  - nope"), where: meta + ":8", says: []string{"invalid flow map"}},
		"nested field":    {files: with("next_step: {at: 2026-01-01, x: b}"), where: meta + ":7", says: []string{"unsupported nested field", "Delete the extra field"}},
		"unknown key":     {files: with("applied: 2026-01-01"), where: meta + ":7", says: []string{"unsupported Application field", "notes.md"}},
		"followed up":     {files: with("followed_up: soon"), where: meta + ":7", says: []string{"invalid followed_up date", "YYYY-MM-DD"}},
		"newer record":    {files: changed("schema: 1", "schema: 2"), where: meta + ":1", says: []string{"newer than this version", "Update Rolecall"}},
		"no title":        {files: changed("title: Engineer\n", ""), where: meta, says: []string{"missing title", "Add a title: line"}},
		"empty title":     {files: changed("title: Engineer", "title:"), where: meta, says: []string{"missing title", "Add a title: line"}},
		"unlisted Track":  {files: changed("track: SWE", "track: Other"), where: meta, says: []string{"Track is not listed", "workspace.json"}},
		"no record":       {files: file("jobs/SWE/y/jd.md", "ad"), where: "jobs/SWE/y/meta.yml", says: []string{"is missing", "move the folder out of jobs"}},
		"record a folder": {files: file("jobs/SWE/y/meta.yml/z", "a"), where: "jobs/SWE/y/meta.yml", says: []string{"not a regular file", "ordinary file"}},
		"sent manifest":   {files: file("jobs/SWE/x/sent/manifest.yml", "files:\n  - {path: resume.md, bytes: 3}\n"), where: "jobs/SWE/x/sent/manifest.yml:2", says: []string{`"resume.md"`, "Put that file back"}},
		"sent size":       {files: file("jobs/SWE/x/sent/manifest.yml", "files:\n  - {path: resume.md, bytes: x}\n"), where: "jobs/SWE/x/sent/manifest.yml:2", says: []string{"size in bytes", "Correct that line"}},
		"sent entry":      {files: file("jobs/SWE/x/sent/manifest.yml", "files:\n  - nope\n"), where: "jobs/SWE/x/sent/manifest.yml:2", says: []string{"invalid flow map", "Correct that line"}},
		"sent a file":     {files: file("jobs/SWE/x/sent", "a"), where: "jobs/SWE/x/sent", says: []string{"not a folder", "Move that file out"}},
		"sent, no Status": {files: map[string]string{meta: strings.Split(record, "status_log")[0], "jobs/SWE/x/sent/resume.md": "a"}, where: meta, says: []string{"missing Status history", "submitted files", "Add the Statuses"}},
		"settings JSON":   {files: file("workspace.json", "{"), where: "workspace.json", says: []string{"unexpected end of JSON input"}},
		"settings twice":  {files: file("workspace.json", `{"tracks":["SWE"],"tracks":["SWE"]}`), where: "workspace.json", says: []string{"duplicate JSON key"}},
		"newer settings":  {files: file("workspace.json", `{"schema":2,"tracks":["SWE"]}`), where: "workspace.json", says: []string{"newer than this version", "Update Rolecall"}},
		"Track twice":     {files: file("workspace.json", `{"tracks":["SWE","swe"]}`), where: "workspace.json", says: []string{"listed twice"}},
		"Source":          {files: file("workspace.json", `{"tracks":["SWE"],"sources":[{"type":"api"}]}`), where: "workspace.json", says: []string{"wants a name"}},
		"role catalogue":  {files: file("jobs/roles.json", `{"version":2}`), where: "jobs/roles.json", says: []string{"invalid role catalogue"}},
		"role Track":      {files: file("jobs/roles.json", `{"version":1,"roles":[{"id":"a","track":"Nope","titles":["x"]}]}`), where: "jobs/roles.json", says: []string{"Track is not in workspace.json", "Add the Track"}},
		"Profile text":    {files: file("profile/projects.md", "\xff"), where: "profile/projects.md", says: []string{"expected plain UTF-8 text", "Save it as UTF-8"}},
		"Profile NUL":     {files: file("profile/projects.md", "a\x00b"), where: "profile/projects.md", says: []string{"NUL", "plain-text copy"}},
		"form answers":    {files: file("profile/form-answers.yml", "nonsense: [\n"), where: "profile/form-answers.yml:1", says: []string{"cannot read the value of nonsense"}},
		"linked file":     {links: [2]string{"meta.yml", "jobs/SWE/x/jd.md"}, where: "jobs/SWE/x/jd.md", says: []string{"expected regular Workspace file", "Replace the link"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), "workspace")
			files := map[string]string{"workspace.json": settings, meta: record}
			for path, content := range c.files {
				files[path] = content
			}
			// A folder of its own has no record but the one the case gives it.
			for path, content := range files {
				full := filepath.Join(root, filepath.FromSlash(path))
				if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.links[0] != "" {
				if err := os.Symlink(c.links[0], filepath.Join(root, filepath.FromSlash(c.links[1]))); err != nil {
					t.Skip("this system makes no symbolic links:", err)
				}
			}
			s, err := store.OpenWorkspace(root)
			if err == nil {
				_ = s.Close()
				t.Fatal("the Workspace opened")
			}
			message := err.Error()
			where := filepath.Join(root, filepath.FromSlash(c.where)) + ": "
			if strings.Count(message, where) != 1 {
				t.Errorf("want %q once in %q", where, message)
			}
			for _, want := range append(c.says, again) {
				if !strings.Contains(message, want) {
					t.Errorf("want %q in %q", want, message)
				}
			}
			if _, err := os.Lstat(filepath.Join(root, "rolecall.sqlite")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a database was made: %v", err)
			}
			for path, content := range files {
				if data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path))); c.links[1] != path && (err != nil || string(data) != content) {
					t.Errorf("%s changed: %q, %v", path, data, err)
				}
			}
		})
	}
}
