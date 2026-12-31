package screens

import (
	"errors"
	"html"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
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
	page.PrivacyNotes = a.workspace.PrivacyNotes()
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
	if pickedSource && strings.HasPrefix(name, "//wsl.localhost/") {
		return true
	}
	return !strings.HasPrefix(name, "//") && !strings.HasPrefix(name, "/??/") && !strings.HasPrefix(name, "/device/")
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

func (a *app) saveBackup(w http.ResponseWriter, r *http.Request) {
	dest, err := a.backupPath(r, "backup-destination")
	if err != nil {
		backupResult(w, err, "")
		return
	}
	note, err := a.workspace.BackupReport(dest)
	backupResult(w, err, strings.TrimSpace("Backup saved. "+note))
}

func (a *app) restoreBackup(w http.ResponseWriter, r *http.Request) {
	source, err := a.backupPath(r, restoreSourceID)
	if err != nil {
		backupResult(w, err, "")
		return
	}
	dest, err := a.backupPath(r, "restore-destination")
	if err != nil {
		backupResult(w, err, "")
		return
	}
	report, err := store.RestoreBackupReport(source, dest, a.workspace.Root())
	backupResult(w, err, "Restored to a new folder. "+report.Note()+"Your current Workspace is still open. Start Rolecall with --dir and the new path to switch.")
}

func backupResult(w http.ResponseWriter, err error, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		message = err.Error()
	}
	_, _ = io.WriteString(w, html.EscapeString(message))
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
func (a *app) copyToDefault(w http.ResponseWriter, _ *http.Request) {
	home, err := os.UserHomeDir()
	if err != nil {
		backupResult(w, err, "")
		return
	}
	dest := configfile.DefaultWorkspace(home)
	if _, err = os.Lstat(dest); !os.IsNotExist(err) {
		if err == nil {
			err = errors.New("Default Workspace already exists")
		}
		backupResult(w, err, "")
		return
	}
	parent := filepath.Join(filepath.Dir(dest), "backups")
	const backupDirMode = 0o700
	if err = os.MkdirAll(parent, backupDirMode); err != nil {
		backupResult(w, err, "")
		return
	}
	backup, err := newBackupChild(parent, "before-move", a.workspace.Root())
	note := ""
	if err == nil {
		note, err = a.workspace.BackupReport(backup)
	}
	if err != nil {
		backupResult(w, err, "")
		return
	}
	report, err := store.RestoreBackupReport(backup, dest, a.workspace.Root())
	if note != "" {
		note += " "
	}
	backupResult(w, err, "Verified a copy at "+dest+". "+note+report.Note()+"Use Folders and editor → Switch Workspace to open it, then restart AI clients.")
}
