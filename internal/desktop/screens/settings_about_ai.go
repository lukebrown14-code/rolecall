package screens

import "github.com/lukebrown14-code/rolecall/internal/store"

// About your AI lists everything an AI client can read, in one place. It holds no setting.

// aiReads is one reason an AI client reads something, and what it reads for it.
type aiReads struct {
	Why   string
	Items []aiRead
}

// aiRead is one thing it reads. Href is the page that changes it, or "" when there is none.
type aiRead struct{ Name, What, Href string }

// aiConnected reports that an AI client has used this Workspace.
func (a *app) aiConnected() bool {
	_, ok := a.workspace.LastClientConnection()
	return ok
}

// connectAIValue is Connect your AI in the directory.
func (a *app) connectAIValue(*settingsRead) string {
	if last, ok := a.workspace.LastClientConnection(); ok {
		return store.DisplayText(last.Name)
	}
	return "Not connected"
}

func (a *app) aboutAIPage(page *settingsPage, _ *settingsRead) error {
	setting := func(slug string) string { return a.settingsHref(settingsView{Page: slug}) }
	profile := func(name string) string { return a.profileHref(profilePageNamed(name).Parts[0]) }
	page.AboutAI = []aiReads{
		{"To write documents and judge your fit, it reads", []aiRead{
			{"Experience, projects and education", "What you have done. These and Evidence are the facts a document may use.", profile(profileHeadingExperience)},
			{"Evidence", "Figures and feedback a document may also use.", profile(pageEvidence)},
			{"Skills", "What a resume’s skills are chosen from.", profile(pageSkills)},
			{pageHeadlines, "Your title line for each Track, and an opening paragraph.", profile(pageHeadlines)},
			{pageWriting, "What no document may say, and how it should sound.", profile(pageWriting)},
			{profileHeadingContact, "Name, email and phone, for the top of each document.", profile(profileHeadingContact)},
			{"Document limits", "How long a resume or cover letter may be.", setting(pageDocuments)},
		}},
		{"To find jobs, it reads", []aiRead{
			{"Tracks", "The roles you want, and how to present you for each.", setting(pageTracks)},
			{"Job search", "The places, pay and work rights it searches with.", setting(pageJobSearch)},
			{"Job boards", "Where it looks.", setting(pageJobBoards)},
			{"Ads to skip", "Which results it leaves out.", setting(pageLimits)},
		}},
		{"It can also read", []aiRead{
			{pageAnswers, "Everything you saved there, such as your address, work rights and declarations.", profile(pageAnswers)},
			{"Your applications", "Their ads, notes and documents.", ""},
		}},
		{"Rolecall never shows it", []aiRead{{pagePrivate, "Only you see them.", profile(pagePrivate)}}},
		{"You control it here", []aiRead{
			{"Connect your AI", "Add Rolecall to your AI client.", setting(pageConnectAI)},
			{"What it may change", "Block it, have it ask, or let it go ahead. This covers changes, not reading.", setting(pageGuardrails)},
		}},
	}
	return nil
}
