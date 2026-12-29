package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func (a *app) loadProfileHistory(page *profilePage, view string) error {
	if !a.workspace.HasProfileHistory() {
		return nil
	}
	for _, link := range []struct{ key, name string }{
		{onboardingView, "Start or resume Profile"},
		{"evidence", "Professional evidence"},
		{"answers", "Reusable answers"},
		{"private", "Private context"},
		{profileDocumentView, "Profile history"},
		{profileLinksView, "Links to check"},
	} {
		if view == link.key {
			page.View = view
		}
		page.Views = append(page.Views, profileEntry{
			Name: link.name, Href: a.profilePick(paramView, link.key), Current: view == link.key,
		})
	}
	switch page.View {
	case "":
		return nil
	case onboardingView:
		var err error
		page.Onboarding, err = a.workspace.Onboarding()
		return err
	case profileLinksView:
		var err error
		page.Links, err = documents.UntrustedProfileLinks(a.workspace)
		return err
	}
	versions, err := a.workspace.ProfileHistory(view)
	if err != nil {
		return err
	}
	for _, version := range versions {
		entry := profileVersion{ProfileVersion: version, Markdown: view == profileDocumentView}
		n := len(page.Records)
		if n == 0 || page.Records[n-1].Current.Record != version.Record {
			page.Records = append(page.Records, profileRecord{Current: entry})
		} else {
			page.Records[n-1].Prior = append(page.Records[n-1].Prior, entry)
		}
	}
	return nil
}

type profileRecord struct {
	Current profileVersion
	Prior   []profileVersion
}

type profileVersion struct {
	store.ProfileVersion
	Markdown bool
}

type profilePreview struct {
	HTML    template.HTML
	Partial bool
}

// Preview renders a document's opening without parsing the rest of a long revision.
// The source disclosure holds the complete revision.
func (v profileVersion) Preview() profilePreview {
	const maxBytes, maxLines = 1400, 18
	source := string(frontMatterless([]byte(v.Text)))
	lines := 0
	for i, r := range source {
		if i >= maxBytes || lines >= maxLines {
			return profilePreview{HTML: prose([]byte(source[:i])), Partial: true}
		}
		if r == '\n' {
			lines++
		}
	}
	return profilePreview{HTML: prose([]byte(source))}
}

func (a *app) changeProfileRecord(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		field := q.PostFormValue
		was, _ := strconv.ParseInt(field("was"), 10, 64)
		restore, _ := strconv.ParseInt(field("restore"), 10, 64)
		c := store.ProfileChange{Action: field("action"), Kind: field("kind"), Text: field("text"), Source: field("source"), Application: field("application"), Reason: field("reason"), Was: was, Restore: restore}
		if err := a.workspace.ChangeProfileRecord(c); err != nil {
			message := "Check the text, source and Application. Your changes were not saved."
			if errors.Is(err, store.ErrProfileChanged) {
				message = "This version is unavailable. Refresh and try again."
			}
			draw(w, t, "feedback", feedback{Message: message})
			return
		}
		a.answerProfile(w, t, url.Values{paramView: {c.Kind}}, feedback{Message: "Profile updated"})
	}
}

// profileLinksView lists the Profile links the Owner has not trusted, each with "Trust this
// link" (ADR-0022): a Document build fetches only the links the Owner trusts.
const (
	profileLinksView = "links"
	profileLinksPath = "/profile/links"
	profileLinkParam = "link"
)

// trustProfileLink is POST /profile/links: the Owner trusts one link the view listed, which a
// build may then fetch. It is the only writer of the trusted links.
func (a *app) trustProfileLink(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if err := documents.TrustProfileLink(a.workspace, q.PostFormValue(profileLinkParam)); err != nil {
			message := "That link could not be trusted. Your changes were not saved."
			if errors.Is(err, documents.ErrNotProfileLink) {
				message = "That link is no longer in the Profile, or is already trusted. Refresh and try again."
			}
			draw(w, t, "feedback", feedback{Message: message})
			return
		}
		a.answerProfile(w, t, url.Values{paramView: {profileLinksView}}, feedback{Message: "Link trusted"})
	}
}
