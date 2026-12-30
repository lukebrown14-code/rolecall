package store

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A restore that renames must leave every name Rolecall reads, and every path its records
// hold, leading to what it led to in the backup. Only a path under a folder of jobs/ is
// rewritten to follow a rename; anything else that would lead elsewhere restores nothing.

// ErrRecordedName reports a backup that cannot be restored under other names.
var ErrRecordedName = errors.New("restoring it under another name would make Rolecall's records lead to other content")

// applicationDepth is how many parts an Application folder's path has.
const applicationDepth = 3

// Names and endings that more than one place uses.
const (
	answersFile = "answers.md"
	textExt     = ".txt"
)

// inApplication are the files and folders Rolecall reads by name in an Application folder.
var inApplication = []string{
	jdFile, fitFile, gapsFile, resumeFile, coverLetterFile, "follow-up.md", "prep.md", answersFile,
	"notes.md", metaFile, outDir, sentDir, attachedDir, previousDir,
}

// builtPDFs are the names the built Documents have.
var builtPDFs = []string{"Resume.pdf", "Cover Letter.pdf"}

// managedNames are the names Rolecall reads in the folder dir, a restored folder's old path.
func managedNames(dir string) []string {
	parts := strings.Split(dir, "/")
	switch {
	case dir == ".":
		return append(workspaceNames(), sealedNames...)
	case dir == jobsSegment:
		return []string{ArchiveDir, ManualSweepsDir, "roles.json", sweepReportFile}
	case dir == profileDir:
		return []string{masterProfileName}
	case parts[0] != jobsSegment:
		return nil
	case len(parts) == applicationDepth:
		return inApplication
	case len(parts) != applicationDepth+1:
		return nil
	}
	switch last := parts[applicationDepth]; {
	case last == outDir:
		return builtPDFs
	case last == sentDir || strings.HasPrefix(last, submissionPrefix):
		return []string{sentManifest, outDir}
	case last == attachedDir:
		return attachedDocuments
	}
	return nil
}

// recordedPaths are the paths, with slashes, that the database db and the manifests among
// names lead to, as they are written there. db is nil when there is no database, and read
// gives the bytes of one of names.
func recordedPaths(db *sql.DB, names []string, read func(string) ([]byte, error)) ([]string, error) {
	var found []string
	add := func(parts ...string) { found = append(found, path.Join(parts...)) }
	for _, name := range names {
		parts := strings.Split(name, "/")
		if len(parts) <= applicationDepth+1 || parts[0] != jobsSegment || path.Base(name) != sentManifest {
			continue
		}
		data, err := read(name)
		if err != nil {
			return nil, err
		}
		for line := range strings.SplitSeq(string(data), "\n") {
			raw, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "  - ")
			if !ok {
				continue
			}
			if entry, _, err := parseFlow(raw); err == nil && entry["path"] != "" {
				add(path.Dir(name), entry["path"])
			}
		}
	}
	if db == nil {
		return found, nil
	}
	each := func(table, query string, row func(a, b, c string)) error {
		var exists bool
		// A database from before an upgrade may lack a table.
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=?)", table).Scan(&exists); err != nil || !exists {
			return err
		}
		rows, err := db.Query(query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var a, b, c string
			if err := rows.Scan(&a, &b, &c); err != nil {
				return err
			}
			row(a, b, c)
		}
		return rows.Err()
	}
	// Attachments came later than the versions of Documents.
	attachment := "''"
	var has bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('document_versions') WHERE name='attachment_name')").Scan(&has); err != nil {
		return nil, err
	}
	if has {
		attachment = "coalesce(v.attachment_name,'')"
	}
	versions := "SELECT a.folder,v.name," + attachment + " FROM document_versions v JOIN applications a ON a.id=v.application_id"
	err := errors.Join(
		each("applications", "SELECT folder,'','' FROM applications", func(folder, _, _ string) {
			add(folder)
			for _, name := range inApplication {
				add(folder, name)
			}
			for _, name := range builtPDFs {
				add(folder, outDir, name)
			}
		}),
		each("application_sent_files", "SELECT path,'','' FROM application_sent_files", func(at, _, _ string) { add(at) }),
		each("resume_sources", "SELECT path,'','' FROM resume_sources", func(at, _, _ string) { add(resumeSourcesDir, at) }),
		each("document_versions", versions, func(folder, name, attached string) {
			if doc := attachmentDocument(name); doc != "" {
				if attached != "" {
					add(folder, attachedDir, doc, attached)
				}
				return
			}
			add(folder, name)
		}),
		each("browser_submissions", `SELECT a.folder,b.attempt,'' FROM browser_submissions b
 JOIN applications a ON a.id=b.application_id`, func(folder, attempt, _ string) {
			for _, dir := range []string{submissionPrefix + attempt, sentDir} {
				add(folder, dir, sentManifest)
				for _, name := range builtPDFs {
					add(folder, dir, outDir, name)
				}
			}
		}),
		each("profile_versions", "SELECT DISTINCT application,'','' FROM profile_versions WHERE application<>''", func(id, _, _ string) {
			add(jobsSegment, id)
		}),
	)
	return found, err
}

// restoredPath is where a restore that gives names the places in to puts the record at.
func restoredPath(at string, to map[string]string) string {
	parts := strings.Split(at, "/")
	if parts[0] != jobsSegment || len(parts) == 1 {
		return at
	}
	for n := min(len(parts), applicationDepth); n > 1; n-- {
		if moved, ok := to[strings.Join(parts[:n], "/")]; ok {
			return path.Join(moved, strings.Join(parts[n:], "/"))
		}
	}
	// A Track with no folder yet, or whose folder the backup lacks.
	parts[1] = TrackFolder(parts[1])
	return strings.Join(parts, "/")
}

// restorePlan is what a restore writes: the backup's names, and where each goes.
type restorePlan struct {
	names []string
	to    map[string]string
	// renames is true when the disk restored to cannot keep every name as it is.
	renames bool
}

// planRestore decides where each of names is restored. The records are read from the backup
// to keep their names for them; they are checked again, in the copy, by settle. folds is as
// for restoreNames.
func planRestore(source string, names []string, folds bool, read func(string) ([]byte, error)) restorePlan {
	used := map[string]bool{}
	renames := windowsNames || folds
	if renames {
		var db *sql.DB
		if slices.Contains(names, databaseName) {
			// Unchanging, so that SQLite makes no files in the backup.
			db, _ = openWorkspaceDB(source, "&immutable=1")
		}
		// What cannot be read here is found when the copy is checked.
		recorded, _ := recordedPaths(db, names, read)
		if db != nil {
			_ = db.Close()
		}
		for _, at := range recorded {
			for ; at != "." && !used[at]; at = path.Dir(at) {
				used[at] = true
			}
		}
	}
	return restorePlan{names, restoreNames(names, used, folds), renames}
}

// settle checks that every record in the copy at stage leads to what it did in the backup,
// and rewrites those that follow a renamed folder.
func (p restorePlan) settle(stage string) (err error) {
	if !p.renames {
		return nil
	}
	var db *sql.DB
	if _, err := os.Lstat(filepath.Join(stage, databaseName)); err == nil {
		if db, err = workspaceDB(stage); err != nil {
			return err
		}
		defer func() { err = errors.Join(err, db.Close()) }()
	}
	recorded, err := recordedPaths(db, p.names, func(name string) ([]byte, error) {
		return readRegular(filepath.Join(stage, filepath.FromSlash(p.to[name])))
	})
	if err != nil {
		return err
	}
	held := map[string]bool{}
	for _, name := range p.names {
		held[name] = true
	}
	// Windows finds a file whatever the letter case it is asked for in.
	from := map[string]string{}
	for name, as := range p.to {
		from[strings.ToUpper(as)] = name
	}
	for _, at := range recorded {
		was := ""
		if held[at] {
			was = at
		}
		if now := from[strings.ToUpper(restoredPath(at, p.to))]; now != was {
			return fmt.Errorf("this backup holds %s, which this computer cannot keep under that name, and %w. Nothing was restored",
				DisplayText(at), ErrRecordedName)
		}
	}
	if db == nil {
		return nil
	}
	return rewritePaths(db, p.to)
}

// rewritePaths makes the database's paths follow the folders that were renamed.
func rewritePaths(db *sql.DB, to map[string]string) (err error) {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, c := range []struct{ table, column, under string }{
		{"applications", "folder", ""},
		{"application_sent_files", "path", ""},
		// The id of an Application, which is its path under jobs/.
		{"profile_versions", "application", jobsSegment + "/"},
	} {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=?)", c.table).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		moved := map[string]string{}
		err := queried(tx, func(rows *sql.Rows) error {
			var at string
			if err := rows.Scan(&at); err != nil {
				return err
			}
			if at != "" {
				if now := restoredPath(c.under+at, to); now != c.under+at {
					moved[at] = strings.TrimPrefix(now, c.under)
				}
			}
			return nil
		}, "SELECT DISTINCT "+c.column+" FROM "+c.table) //nolint:gosec // names from the list above
		if err != nil {
			return err
		}
		for _, was := range slices.Sorted(maps.Keys(moved)) {
			if _, err := tx.Exec("UPDATE "+c.table+" SET "+c.column+"=? WHERE "+c.column+"=?", moved[was], was); err != nil { //nolint:gosec // as above
				return err
			}
		}
	}
	return tx.Commit()
}

// writeRenamedList saves every rename in a file beside dest, so that each can be seen however
// many there are. Names are quoted, so that nothing in one is hidden.
func writeRenamedList(dest string, renamed []Renamed) (string, error) {
	var list strings.Builder
	list.WriteString("Rolecall gave these files and folders another name when it restored " + strconv.Quote(dest) +
		", because this computer cannot keep the old one. Each line has the old name and then the new one.\r\n\r\n")
	for _, r := range renamed {
		list.WriteString(strconv.Quote(r.Path) + " as " + strconv.Quote(r.As) + "\r\n")
	}
	for n := 1; ; n++ {
		at := dest + "-renamed-files"
		if n > 1 {
			at += "-" + strconv.Itoa(n)
		}
		at += textExt
		if err := writeNew(at, []byte(list.String())); !errors.Is(err, os.ErrExist) {
			return at, err
		}
	}
}
