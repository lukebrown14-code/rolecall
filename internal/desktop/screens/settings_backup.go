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
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	backupDestinationID  = "backup-destination"
	restoreSourceID      = "restore-source"
	restoreDestinationID = "restore-destination"
)

const backupPickPath = "/settings/backup/pick"

type backupPathField struct {
	ID, Name, Label, Hint string
	PickLabel, PickTitle  string
	ChildPrefix, Value    string
	Picked                bool
}

var backupPathFields = map[string]backupPathField{
	backupDestinationID: {
		ID: backupDestinationID, Name: "destination", Label: "New backup folder",
		Hint:      "Enter a full path to a new folder, for example /home/you/Backups/rolecall-backup.",
		PickLabel: "Choose backup parent…", PickTitle: "Choose a parent folder for the backup", ChildPrefix: "rolecall-backup",
	},
	restoreSourceID: {
		ID: restoreSourceID, Name: "source", Label: "Existing backup folder",
		Hint:      "Use the full path to the folder created by Save backup.",
		PickLabel: "Choose existing backup…", PickTitle: "Choose an existing Rolecall backup folder",
	},
	restoreDestinationID: {
		ID: restoreDestinationID, Name: "destination", Label: "New Workspace folder",
		Hint:      "Enter a full path to a new folder, for example /home/you/Workspaces/rolecall-restored.",
		PickLabel: "Choose restore parent…", PickTitle: "Choose a parent folder for the restored Workspace", ChildPrefix: "rolecall-restored",
	},
}

// backupPage is the three copies: one to restore from, a restore, and one to read or share.
func (a *app) backupPage(page *settingsPage, _ *settingsRead) error {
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
				initial = filepath.Dir(picked)
			}
		}
		answered := awaitOwner(w)
		path, chosen, err := a.host.PickFolder(r.Context(), field.PickTitle, initial)
		answered()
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

// pickedBackupPath is the folder the native picker last returned for a field, or "".
func (a *app) pickedBackupPath(id string) string {
	picked, _ := a.backupPicks.Load(id)
	path, _ := picked.(string)
	return path
}

// allowedBackupPath reports whether a path is on this computer, before any file call. A backup
// to restore from may also be a WSL folder, once the native picker has returned it.
func allowedBackupPath(path string, pickedSource bool) bool {
	name := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	if pickedSource && (strings.HasPrefix(name, "//wsl.localhost/") || strings.HasPrefix(name, "//wsl$/")) {
		return true
	}
	return !configfile.NetworkOrDevicePath(path)
}

// backupPath is the folder a form names for a field. In the window it must be the one the
// native picker returned; browser mode has no picker, so there the Owner types it.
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
	dest, err := a.backupPath(r, backupDestinationID)
	if err == nil {
		err = a.workspace.Backup(dest)
	}
	backupResult(w, err, "Backup saved.")
}

func (a *app) restoreBackup(w http.ResponseWriter, r *http.Request) {
	source, err := a.backupPath(r, restoreSourceID)
	if err != nil {
		backupResult(w, err, "")
		return
	}
	dest, err := a.backupPath(r, restoreDestinationID)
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

// Complete the archive before sending download headers so an export error can
// be reported as a page and never leaves the browser with a partial ZIP.
func (a *app) portableExport(w http.ResponseWriter, q *http.Request, downloads *template.Template) {
	file, err := os.CreateTemp("", "rolecall-export-*.zip")
	if err != nil {
		http.Error(w, "Could not create a temporary export. Check the available disk space and try again.", http.StatusInternalServerError)
		return
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()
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
	if err == nil {
		err = a.workspace.Backup(backup)
	}
	if err != nil {
		backupResult(w, err, "")
		return
	}
	report, err := store.RestoreBackupReport(backup, dest, a.workspace.Root())
	backupResult(w, err, "Verified a copy at "+dest+". "+report.Note()+"Use Folders and editor → Switch Workspace to open it, then restart AI clients.")
}
