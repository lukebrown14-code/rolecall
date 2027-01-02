package screens

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const restoreSourceID = "restore-source"
const backupPickPath = "/settings/backup/pick"

type backupPathField struct {
	ID, Name, Label, Hint string
	PickLabel, PickTitle  string
	ChildPrefix, Value    string
	Picked                bool
}

var backupPathFields = map[string]backupPathField{
	"backup-destination": {
		ID: "backup-destination", Name: "destination", Label: "New backup folder",
		Hint:      "Enter a full path to a new folder, for example /home/you/Backups/rolecall-backup.",
		PickLabel: "Choose backup parent…", PickTitle: "Choose a parent folder for the backup", ChildPrefix: "rolecall-backup",
	},
	restoreSourceID: {
		ID: restoreSourceID, Name: "source", Label: "Existing backup folder",
		Hint:      "Use the full path to the folder created by Save backup.",
		PickLabel: "Choose existing backup…", PickTitle: "Choose an existing Rolecall backup folder",
	},
	"restore-destination": {
		ID: "restore-destination", Name: "destination", Label: "New Workspace folder",
		Hint:      "Enter a full path to a new folder, for example /home/you/Workspaces/rolecall-restored.",
		PickLabel: "Choose restore parent…", PickTitle: "Choose a parent folder for the restored Workspace", ChildPrefix: "rolecall-restored",
	},
}

// firstBackupNotice is the backup taken before the first open, or nil when there is none
// or the Owner has dismissed the notice.
func (a *app) firstBackupNotice() *store.FirstOpen {
	if first := a.workspace.FirstOpenBackup(); first.Backup != "" && !first.Seen {
		return &first
	}
	return nil
}

func (a *app) dismissFirstBackup(w http.ResponseWriter, _ *http.Request) {
	dismissed(a, w, a.workspace.DismissFirstOpenBackup())
}

func (a *app) dismissPrivacyNotes(w http.ResponseWriter, _ *http.Request) {
	dismissed(a, w, a.workspace.DismissPrivacyNotes())
}

func (a *app) dismissOldRecords(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		dismissed(a, w, err)
		return
	}
	dismissed(a, w, a.workspace.DismissOldRecords(r.PostForm[oldRecordParam]))
}

// oldRecordParam holds the key of each old record that the notice shows, so that its button
// dismisses those and no others.
const oldRecordParam = "record"

type oldRecordsNotice struct{ All, Changed, Unread []store.OldRecord }

func (a *app) oldRecordsNotice() (n oldRecordsNotice) {
	n.All = a.workspace.ChangedOldRecords()
	for _, record := range n.All {
		if record.Unread {
			n.Unread = append(n.Unread, record)
		} else {
			n.Changed = append(n.Changed, record)
		}
	}
	return n
}

// dismissed answers a notice's button: with nothing, which takes the notice away, or with err.
func dismissed(a *app, w http.ResponseWriter, err error) {
	if err != nil {
		w.Header().Set("HX-Retarget", "#feedback")
		w.Header().Set("HX-Reswap", "innerHTML")
		draw(w, a.parse(), "feedback", feedback{Message: "Could not dismiss the notice: " + store.DisplayText(err.Error())})
	}
}

// backupPage is the three copies: one to restore from, a restore, and one to read or share.
func (a *app) backupPage(page *settingsPage, _ *settingsRead) error {
	if first := a.workspace.FirstOpenBackup(); first.Backup != "" {
		page.FirstOpenBackup = &first
	}
	page.PrivacyNotes = a.workspace.AllPrivacyNotes()
	page.BackupPaths, page.ExportURL = backupPathFields, a.path(portableExportPath)
	if home, err := os.UserHomeDir(); err == nil {
		_, err = os.Lstat(configfile.DefaultWorkspace(home))
		page.OfferMigration = os.IsNotExist(err)
	}
	return nil
}

type backupPickReply struct {
	Field   *backupPathField
	Message string
}

// pickBackupFolder fills one field. Backup and restore only run on the form's submit.
func (a *app) pickBackupFolder(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		field, ok := backupPathFields[r.URL.Query().Get("field")]
		if !ok || !a.hasHost() {
			http.NotFound(w, r)
			return
		}
		initial := filepath.Dir(a.workspace.Root())
		if picked := a.pickedBackupPath(field.ID); picked != "" {
			initial = picked
			if field.ChildPrefix != "" {
				initial = filepath.Dir(initial)
			}
		}
		path, chosen, err := a.server.pickFolder(w, r, field.PickTitle, initial)
		if err != nil {
			draw(w, t, "backup-pick-reply", backupPickReply{Message: "Could not open the folder picker. Try again."})
			return
		}
		if !chosen || path == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !filepath.IsAbs(path) || !allowedBackupPath(path, field.ID == restoreSourceID) {
			draw(w, t, "backup-pick-reply", backupPickReply{Message: "Choose a local folder with a full path."})
			return
		}
		field.Value, field.Picked = filepath.Clean(path), true
		message := "Backup folder selected."
		if field.ChildPrefix != "" {
			stem := field.ChildPrefix + "-" + a.clock().Format(time.DateOnly)
			field.Value, err = newBackupChild(path, stem, a.workspace.Root(), a.pickedBackupPath(restoreSourceID))
			if err != nil {
				draw(w, t, "backup-pick-reply", backupPickReply{Message: err.Error()})
				return
			}
			message = "New folder selected."
		}
		a.backupPicks.Store(field.ID, field.Value)
		draw(w, t, "backup-pick-reply", backupPickReply{Field: &field, Message: message})
	}
}

// newBackupChild suggests an unused name inside the chosen parent. The Store still
// validates the final paths when the Owner submits the form.
func newBackupChild(parent, stem string, protected ...string) (string, error) {
	canonical, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", errors.New("Could not open that parent folder. Choose another folder")
	}
	for _, folder := range protected {
		if !filepath.IsAbs(folder) {
			continue
		}
		root, err := filepath.EvalSymlinks(folder)
		if err == nil {
			if rel, err := filepath.Rel(root, canonical); err == nil && filepath.IsLocal(rel) {
				return "", errors.New("Choose a parent folder outside the Workspace and backup")
			}
		}
	}
	path := filepath.Join(parent, stem)
	for suffix := 2; ; suffix++ {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return path, nil
		} else if err != nil {
			return "", errors.New("Could not find a new folder name there. Choose another parent folder")
		}
		path = filepath.Join(parent, stem+"-"+strconv.Itoa(suffix))
	}
}

func (a *app) pickedBackupPath(id string) string {
	picked, _ := a.backupPicks.Load(id)
	path, _ := picked.(string)
	return path
}

// Check before any filesystem call, including cleaning a picker result. Both
// slash styles can introduce a Windows UNC or device name.
func allowedBackupPath(path string, pickedSource bool) bool {
	name := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	if pickedSource && (strings.HasPrefix(name, "//wsl.localhost/") || strings.HasPrefix(name, "//wsl$/")) {
		return true
	}
	return !configfile.NetworkOrDevicePath(path)
}

func (a *app) backupPath(r *http.Request, id string) (string, error) {
	path := r.PostFormValue(backupPathFields[id].Name)
	if a.hasHost() && (path == "" || path != a.pickedBackupPath(id)) {
		return "", errors.New("Choose the folder with the folder picker")
	}
	if !allowedBackupPath(path, a.hasHost() && id == restoreSourceID) {
		return "", errors.New("Choose a local folder")
	}
	return path, nil
}

func (a *app) saveBackup(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dest, err := a.backupPath(r, "backup-destination")
		if err != nil {
			backupResult(w, t, err, "", nil, "")
			return
		}
		note, err := a.workspace.BackupReport(dest)
		answersDraft(w, err)
		backupResult(w, t, err, saidOf("Backup saved.", note.Rest), note.Lists, "")
	}
}

func (a *app) restoreBackup(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		source, err := a.backupPath(r, restoreSourceID)
		if err != nil {
			backupResult(w, t, err, "", nil, "")
			return
		}
		dest, err := a.backupPath(r, "restore-destination")
		if err != nil {
			backupResult(w, t, err, "", nil, "")
			return
		}
		next := "Start Rolecall with --dir and the new path to switch."
		if a.hasHost() {
			next = "To open the new folder, use Settings → Folders and editor → Switch Workspace."
		}
		report, err := store.RestoreBackupReport(source, dest, a.workspace.Root())
		answersDraft(w, err)
		backupResult(w, t, err, "Restored to a new folder. "+report.Rest(), report.Lists(),
			"Your current Workspace is still open. "+next)
	}
}

// answersDraft tells the page that what this form sent is no longer an unsaved edit. The page
// draws only the result below the form, so nothing else would.
func answersDraft(w http.ResponseWriter, err error) {
	if err == nil {
		w.Header().Set("HX-Trigger", "rolecall:kept")
	}
}

// manyNames is the most names that a message gives in its sentence.
const manyNames = 20

// backupMessage is what a backup or a restore says: the sentences, and below them the names of
// the files there are very many of.
type backupMessage struct {
	Says   string
	Folded []store.FileList
}

// saidOf is each of parts that says something, with a space after it.
func saidOf(parts ...string) string {
	var said strings.Builder
	for _, part := range parts {
		if part != "" {
			said.WriteString(strings.TrimSuffix(part, " ") + " ")
		}
	}
	return said.String()
}

// backupResult writes before, lists and after, or err. Of a list with very many names, the
// sentences say how many and what to do, and the names are folded away.
func backupResult(w http.ResponseWriter, t *template.Template, err error, before string, lists []store.FileList, after string) {
	if err != nil {
		draw(w, t, "backup-result", backupMessage{Says: err.Error()})
		return
	}
	says, message := before, backupMessage{}
	for _, l := range lists {
		if len(l.Names) <= manyNames {
			says += l.Sentence()
			continue
		}
		says += fmt.Sprintf("%s: %d files or folders. %s ", l.Says, len(l.Names), l.Then)
		message.Folded = append(message.Folded, l)
	}
	// Not a space within is taken out: a name may have two in a row.
	message.Says = strings.TrimSpace(says + after)
	draw(w, t, "backup-result", message)
}

const portableExportPath = "/settings/export"

// noteTemporary notes for the Owner why others may read what Rolecall puts in the temporary folder.
func (a *app) noteTemporary(exposed error) {
	a.workspace.NotePrivacy(private.Note("What Rolecall puts in the temporary folder", exposed), private.CannotLimit(exposed))
}

// Complete the archive before sending download headers so an export error can
// be reported as a page and never leaves the browser with a partial ZIP.
func (a *app) portableExport(w http.ResponseWriter, q *http.Request, downloads *template.Template) {
	file, exposed, err := private.CreateTemp("", "rolecall-export-*.zip")
	if err != nil {
		http.Error(w, "Could not create a temporary export. Check the available disk space and try again.", http.StatusInternalServerError)
		return
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
	a.noteTemporary(exposed)
	if err := a.workspace.WritePortableExport(q.Context(), file); err != nil {
		http.Error(w, "Could not export the Workspace. Check that its records and Documents are readable and try again.", http.StatusInternalServerError)
		return
	}
	size, err := file.Seek(0, io.SeekCurrent)
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		http.Error(w, "Could not read the temporary export. Try again.", http.StatusInternalServerError)
		return
	}
	if downloads != nil {
		a.saveDownload(w, q, downloads, "rolecall-export.zip", file)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", attachmentHeader("rolecall-export.zip"))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(w, file)
}

// copyToDefault leaves both the open Workspace and the machine setting alone
// until the Owner explicitly switches to the verified copy.
func (a *app) copyToDefault(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		home, err := os.UserHomeDir()
		if err != nil {
			backupResult(w, t, err, "", nil, "")
			return
		}
		dest := configfile.DefaultWorkspace(home)
		if _, err = os.Lstat(dest); !os.IsNotExist(err) {
			if err == nil {
				err = errors.New("Default Workspace already exists")
			}
			backupResult(w, t, err, "", nil, "")
			return
		}
		parent := filepath.Join(filepath.Dir(dest), "backups")
		const backupDirMode = 0o700
		if err = os.MkdirAll(parent, backupDirMode); err != nil {
			backupResult(w, t, err, "", nil, "")
			return
		}
		backup, err := newBackupChild(parent, "before-move", a.workspace.Root())
		var note store.BackupNote
		if err == nil {
			note, err = a.workspace.BackupReport(backup)
		}
		if err != nil {
			backupResult(w, t, err, "", nil, "")
			return
		}
		report, err := store.RestoreBackupReport(backup, dest, a.workspace.Root())
		backupResult(w, t, err, saidOf("Verified a copy at "+dest+".", note.Rest, report.Rest()),
			slices.Concat(note.Lists, report.Lists()), "Use Folders and editor → Switch Workspace to open it, then restart AI clients.")
	}
}
