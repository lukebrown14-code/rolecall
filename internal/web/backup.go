package web

import (
	"html"
	"io"
	"net/http"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func (a *app) saveBackup(w http.ResponseWriter, r *http.Request) {
	err := a.workspace.Backup(r.PostFormValue("destination"))
	backupResult(w, err, "Backup saved.")
}

func (a *app) restoreBackup(w http.ResponseWriter, r *http.Request) {
	err := store.RestoreBackup(r.PostFormValue("source"), r.PostFormValue("destination"), a.workspace.Root())
	backupResult(w, err, "Restored to a new folder. Your current Workspace is still open. Start Rolecall with --dir and the new path to switch.")
}

func backupResult(w http.ResponseWriter, err error, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err != nil {
		message = err.Error()
	}
	_, _ = io.WriteString(w, html.EscapeString(message))
}
