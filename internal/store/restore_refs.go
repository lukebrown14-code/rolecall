package store

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// A path that Rolecall reads, derives or records is never given another name: only a file
// it does not use is renamed to make room. The one exception is a Track's or an
// Application's folder, which is renamed together with every record of it.

// ErrRecordedName reports a backup that cannot be restored without changing the name of
// something Rolecall uses.
var ErrRecordedName = errors.New("Rolecall gives no other name to a file it uses")

// restoreAdvice is what the Owner does about a name that stops a restore.
const restoreAdvice = "in the original Workspace and save another backup"

// readStored reads a file of the backup being restored. A test sets it.
var readStored = readRegular

// applicationDepth is how many parts an Application folder's path has.
const applicationDepth = 3

// inFolder is how many parts the path of a file directly in a folder has.
const inFolder = 2

// Names and endings that more than one place uses.
const (
	answersFile = "answers.md"
	textExt     = ".txt"
	documentExt = ".md"
)

// snapshotName is what a Document's snapshot is called: the digest of what it holds.
var snapshotName = regexp.MustCompile(`^[0-9a-f]{64}$`)

// TemplateNames are the files of templates/ that a build reads.
var TemplateNames = []string{brandFile, "resume.typ", "cover-letter.typ"}

const templatesDir = "templates"

// brandFile is the brand override at the root, and rolesFile the Sweep's catalogue in jobs/.
const (
	brandFile = "brand.typ"
	rolesFile = "roles.json"
)

// builtPDFs are the names the built Documents have.
var builtPDFs = []string{"Resume.pdf", "Cover Letter.pdf"}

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
	err := errors.Join(
		each("applications", "SELECT folder,'','' FROM applications", func(folder, _, _ string) { add(folder) }),
		each("application_sent_files", "SELECT path,'','' FROM application_sent_files", func(at, _, _ string) { add(at) }),
		each("resume_sources", "SELECT path,'','' FROM resume_sources", func(at, _, _ string) { add(resumeSourcesDir, at) }),
		// An attachment's earlier name is only remembered: the file in its folder is read.
		each("document_versions", "SELECT a.folder,v.name,'' FROM document_versions v JOIN applications a ON a.id=v.application_id",
			func(folder, name, _ string) {
				if attachmentDocument(name) == "" {
					add(folder, name)
				}
			}),
		each("browser_submissions", `SELECT a.folder,b.attempt,'' FROM browser_submissions b
 JOIN applications a ON a.id=b.application_id`, func(folder, attempt, _ string) {
			add(folder, submissionPrefix+attempt, sentManifest)
		}),
		each("profile_versions", "SELECT DISTINCT application,'','' FROM profile_versions WHERE application<>''", func(id, _, _ string) {
			add(jobsSegment, id)
		}),
	)
	return found, err
}

// usedPaths are the paths, with slashes, that Rolecall reads, derives or records among
// names, the files and folders of a Workspace, and recorded, with the folders they are in.
// It is the one place that says which names a restore keeps.
func usedPaths(names, recorded []string) map[string]bool {
	held := map[string]bool{}
	for _, name := range names {
		held[name] = true
	}
	used := map[string]bool{}
	use := func(at string) {
		for ; at != "." && !used[at]; at = path.Dir(at) {
			used[at] = true
		}
	}
	for _, at := range slices.Concat(recorded, reservedPaths(names, recorded)) {
		use(at)
	}
	for _, name := range names {
		if readsByName(name, held) {
			use(name)
		}
		// A CV's PDF is looked for in the folder named for it, whether or not it is there yet.
		if stem, ok := strings.CutSuffix(name, documentExt); ok && path.Dir(stem) == cvDir && path.Base(stem) != "" {
			use(path.Join(cvDir, outDir, path.Base(stem)))
		}
	}
	return used
}

// readsByName reports a path that Rolecall reads because of where it is and what it is
// called. held are the paths of the Workspace.
func readsByName(name string, held map[string]bool) bool {
	parts := strings.Split(name, "/")
	base := parts[len(parts)-1]
	switch parts[0] {
	case versionsDir:
		return len(parts) == applicationDepth && snapshotName.MatchString(base)
	case profileDir:
		return len(parts) == inFolder && (base == masterProfileName || base == formAnswersFile || slices.Contains(profileFileNames, base))
	case templatesDir:
		return len(parts) == inFolder && slices.Contains(TemplateNames, base)
	case cvDir:
		switch {
		case len(parts) == inFolder:
			return strings.HasSuffix(base, documentExt) && base != documentExt
		case len(parts) == applicationDepth && parts[1] == attachedDir:
			return checkAttachedName(base) == nil
		case len(parts) == applicationDepth+1 && parts[1] == outDir:
			return builtName(base) && held[path.Join(cvDir, parts[2]+documentExt)]
		}
	case jobsSegment:
		switch {
		case len(parts) == inFolder:
			return base == rolesFile || base == sweepReportFile
		case len(parts) == applicationDepth && parts[1] == ManualSweepsDir:
			return !strings.HasPrefix(base, ".") && strings.HasSuffix(base, ".json")
		case len(parts) > applicationDepth:
			return readsInApplication(parts[applicationDepth:])
		}
	}
	return false
}

// readsInApplication is readsByName for what is in an Application folder.
func readsInApplication(parts []string) bool {
	base := parts[len(parts)-1]
	switch dir := parts[0]; {
	case len(parts) == 1:
		return slices.Contains(applicationLookups(), base)
	case dir == outDir:
		return len(parts) == inFolder && path.Ext(base) == pdfExt
	case dir == previousDir:
		return len(parts) == inFolder && managedName(base)
	case dir == attachedDir:
		return len(parts) == 3 && slices.Contains(attachedDocuments, parts[1]) && checkAttachedName(base) == nil
	case dir == sentDir || strings.HasPrefix(dir, submissionPrefix):
		if len(parts) == inFolder {
			return base == sentManifest || base == formRecordFile || base == ownerSubmittedMark || slices.Contains(sentFiles, base)
		}
		return readsInApplication(parts[1:])
	}
	return false
}

// restoredPath is where a restore that gives names the places in to puts the record at.
func restoredPath(at string, to map[string]string) string {
	parts := strings.Split(at, "/")
	if parts[0] != jobsSegment || len(parts) == 1 {
		return at
	}
	// A manual Sweep's log is a file where an Application's folder would be.
	depth := applicationDepth
	if parts[1] == ManualSweepsDir {
		depth--
	}
	for n := min(len(parts), depth); n > 1; n-- {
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
	var used map[string]bool
	renames := windowsNames || folds
	if renames {
		var db *sql.DB
		info, err := os.Lstat(filepath.Join(source, databaseName))
		if slices.Contains(names, databaseName) && err == nil && info.Mode().IsRegular() {
			// Unchanging, so that SQLite makes no files in the backup.
			db, _ = openWorkspaceDB(source, "&immutable=1")
		}
		// What cannot be read here is found when the copy is checked.
		recorded, _ := recordedPaths(db, names, read)
		if db != nil {
			_ = db.Close()
		}
		used = usedPaths(names, recorded)
	}
	return restorePlan{names, restoreNames(names, used, folds), renames}
}

// settle checks the copy at stage: everything Rolecall uses leads to what it did in the
// backup, and nothing else has taken a name it reads. It then rewrites the records of
// renamed folders.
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
	if err := p.check(usedPaths(p.names, recorded)); err != nil {
		return err
	}
	if db == nil {
		return nil
	}
	return rewritePaths(db, p.to)
}

// check compares what is used with where the plan puts each name.
func (p restorePlan) check(used map[string]bool) error {
	held, staged := map[string]bool{}, map[string]bool{}
	// Windows and a Mac find a file whatever the letter case it is asked for in.
	from := map[string]string{}
	for _, name := range p.names {
		held[name], staged[p.to[name]] = true, true
		from[strings.ToUpper(p.to[name])] = name
	}
	cv := func(name string) bool { return path.Dir(name) == cvDir && path.Ext(name) == documentExt }
	// What the backup holds is looked at first, and its CVs before their folders, so that
	// a refusal names files that are there.
	const (
		heldCV = iota
		heldOther
		absent
	)
	rank := func(name string) int {
		switch {
		case !held[name]:
			return absent
		case cv(name):
			return heldCV
		}
		return heldOther
	}
	for _, at := range slices.SortedFunc(maps.Keys(used), func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
	}) {
		was := ""
		if held[at] {
			was = at
		}
		switch now := from[strings.ToUpper(restoredPath(at, p.to))]; {
		case now == was:
		case was != "" && now != "":
			err := bothNames(was, now)
			if cv(was) && cv(now) {
				err = fmt.Errorf("%w. Give each CV's folder in %s the new name too", err, path.Join(cvDir, outDir))
			}
			return err
		case was != "":
			return fmt.Errorf("this backup holds %s, which this computer cannot keep under that name, and %w. Nothing was restored. Rename it %s",
				DisplayText(was), ErrRecordedName, restoreAdvice)
		default:
			return fmt.Errorf("this backup holds %s, which this computer would also read as %s, where Rolecall looks for a file of its own, and %w. Nothing was restored. Rename it %s",
				DisplayText(now), DisplayText(at), ErrRecordedName, restoreAdvice)
		}
	}
	for _, name := range p.names {
		if !used[name] && readsByName(p.to[name], staged) {
			return fmt.Errorf("this backup holds %s, which Rolecall does not read, but would read as %s, the name this computer can keep, and %w. Nothing was restored. Rename it %s",
				DisplayText(name), DisplayText(p.to[name]), ErrRecordedName, restoreAdvice)
		}
	}
	return nil
}

// bothNames is the refusal of two names that cannot both be kept.
func bothNames(a, b string) error {
	return fmt.Errorf("this backup holds %s and %s, which this computer cannot keep apart, and %w. Nothing was restored. Rename one of them %s",
		DisplayText(min(a, b)), DisplayText(max(a, b)), ErrRecordedName, restoreAdvice)
}

// collided says which two of names led to one file in stage, when err is a copy that found
// its place already taken, as one does on a disk that takes two forms of a letter for one.
// at is where each name was to go.
func collided(err error, stage string, names []string, at func(string) string) error {
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	type file struct {
		name string
		info os.FileInfo
	}
	var seen []file
	for _, name := range slices.Sorted(slices.Values(names)) {
		info, lookErr := os.Lstat(filepath.Join(stage, filepath.FromSlash(at(name))))
		if lookErr != nil {
			continue
		}
		for _, other := range seen {
			if at(other.name) != at(name) && os.SameFile(other.info, info) {
				return bothNames(other.name, name)
			}
		}
		seen = append(seen, file{name, info})
	}
	return err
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
// many there are. Names are quoted, so that nothing in one is hidden. exposed is why others may
// read the list, or nil.
func writeRenamedList(dest string, renamed []Renamed) (path string, exposed, err error) {
	var list strings.Builder
	list.WriteString("Rolecall gave these files and folders another name when it restored " + strconv.Quote(dest) +
		", because this computer cannot keep the old one. Each line has the old name and then the new one.\r\n\r\n")
	for _, r := range renamed {
		list.WriteString(strconv.Quote(r.Path) + " as " + strconv.Quote(r.As) + whyRenamed(r.Path) + "\r\n")
	}
	for n := 1; ; n++ {
		at := dest + "-renamed-files"
		if n > 1 {
			at += "-" + strconv.Itoa(n)
		}
		at += textExt
		f, exposed, err := private.CreateFile(at)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		_, err = f.WriteString(list.String())
		return at, exposed, errors.Join(err, flushFile(f), f.Close())
	}
}

// whyRenamed explains the rename of a file that looks like one of an Application's
// Documents.
func whyRenamed(name string) string {
	parts := strings.Split(name, "/")
	if len(parts) != applicationDepth+1 || parts[0] != jobsSegment {
		return ""
	}
	for _, document := range documentFiles {
		if base := parts[applicationDepth]; base != document && strings.EqualFold(base, document) {
			return ". Rolecall uses the name " + strconv.Quote(document) + " for the active Document, and this file is not it."
		}
	}
	return ""
}
