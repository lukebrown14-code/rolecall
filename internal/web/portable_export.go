package web

import (
	"html/template"
	"io"
	"net/http"
	"os"
	"strconv"
)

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
