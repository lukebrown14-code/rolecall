package screens

import (
	"bytes"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const onboardingView = "onboarding"
const onboardingImportPath = "/profile/onboarding/import"

func (a *app) onboard(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		var c store.OnboardingChange
		var err error
		if q.URL.Path == a.path(onboardingImportPath) {
			c.Action = "import"
			c.Revision, err = strconv.ParseInt(q.URL.Query().Get("revision"), 10, 64)
			if err == nil {
				name, part, e := uploadedFile(q)
				err = e
				if err == nil {
					c.Name = name
					c.Original, err = io.ReadAll(io.LimitReader(part, store.MaxAttachedSize+1))
				}
			}
		} else {
			c.Revision, err = strconv.ParseInt(q.PostFormValue("revision"), 10, 64)
			c.Action = q.PostFormValue("action")
			c.Text = q.PostFormValue("text")
		}
		if err != nil || a.workspace.UpdateOnboarding(c, "Owner") != nil {
			draw(w, t, "feedback", feedback{Message: "Could not save. Refresh to check progress. Use a supported file up to 20 MiB or enter a fact up to 16,000 bytes."})
			return
		}
		a.answerProfile(w, t, url.Values{paramView: {onboardingView}}, feedback{Message: "Saved"})
	}
}

func (a *app) resumeSource(w http.ResponseWriter, q *http.Request, downloads *template.Template) {
	id, _ := strconv.ParseInt(q.URL.Query().Get("id"), 10, 64)
	name, data, err := a.workspace.ResumeSource(id)
	if err != nil {
		http.NotFound(w, q)
		return
	}
	if downloads != nil {
		a.saveDownload(w, q, downloads, name, bytes.NewReader(data))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", attachmentHeader(name))
	_, _ = w.Write(data)
}
