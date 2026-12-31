package upgrade

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// shownRecords reads what only a database holds.
func shownRecords(s *store.Store, f facts) error {
	for _, read := range []func(*store.Store, facts) error{
		shownProfileRecords, shownEvents, shownSearch, shownKept, shownChoices,
	} {
		if err := read(s, f); err != nil {
			return err
		}
	}
	return nil
}

func shownProfileRecords(s *store.Store, f facts) error {
	for _, kind := range []string{"evidence", "private", "document", "answers"} {
		versions, err := s.ProfileHistory(kind)
		if err != nil {
			return err
		}
		slices.SortFunc(versions, func(a, b store.ProfileVersion) int { return int(a.ID - b.ID) })
		for _, v := range versions {
			f.add(entry(v.ID, v.Kind, v.Document, v.Text, v.Removed, v.Source, v.Actor, v.Application, v.Reason, v.Created),
				"profilehistory", strconv.FormatInt(v.Record, 10))
			if v.Document != "" {
				f.add(entry(sum([]byte(v.Text))), "profileversion", v.Document)
			}
		}
	}
	return nil
}

func shownEvents(s *store.Store, f facts) error {
	events, err := s.AllApplicationEvents()
	if err != nil {
		return err
	}
	apps, err := s.Scan()
	if err != nil {
		return err
	}
	for _, a := range apps {
		rel := relative(s, a.Folder)
		all, err := s.ApplicationEvents(rel[len("jobs/"):])
		if err != nil {
			return err
		}
		if len(all) != len(events[a.Folder]) {
			return errors.New(rel + ": its events differ between the two ways of reading them")
		}
		for _, e := range all {
			id := strconv.FormatInt(e.ID, 10)
			revisions := append([]store.EventRevision{e.EventRevision}, e.History...)
			slices.SortFunc(revisions, func(a, b store.EventRevision) int { return int(a.Revision - b.Revision) })
			revisions = slices.CompactFunc(revisions, func(a, b store.EventRevision) bool { return a.Revision == b.Revision })
			for _, r := range revisions {
				f.add(entry(r.Revision, r.Kind, r.Title, r.At, r.Place, r.Contacts, r.Notes, r.Deadline, r.Outcome, r.NextStep), "event", rel, id)
			}
			preparations, err := s.InterviewPreparations(rel[len("jobs/"):], e.ID)
			if err != nil {
				return err
			}
			slices.SortFunc(preparations, func(a, b store.InterviewPreparationVersion) int { return int(a.ID - b.ID) })
			for _, p := range preparations {
				practice, err := json.Marshal(p.Practice)
				if err != nil {
					return err
				}
				questions, err := json.Marshal(p.QuestionsForEmployer)
				if err != nil {
					return err
				}
				f.add(entry(p.EventRevision, p.SavedAt, canonical(practice), canonical(questions)), "preparation", rel, id)
			}
		}
	}
	return nil
}

// skipEntry is all that a Skipped ad says beside its Track and key.
func skipEntry(ad store.SkippedAd) string {
	return entry(ad.Reason, ad.Title, ad.Company, ad.URL, ad.Date, string(ad.PreferencesRevision))
}

func shownSearch(s *store.Store, f facts) error {
	tracks, err := s.Tracks()
	if err != nil {
		return err
	}
	paused, err := s.PausedTracks()
	if err != nil {
		return err
	}
	for _, track := range append([]string{""}, tracks...) {
		for _, ad := range skippedAds {
			// No reason given asks only for the saved one, and writes nothing.
			saved, err := s.DiscoverySkip(store.SkippedAd{Track: track, URL: ad.address, Company: ad.company, Title: ad.title}, ad.text)
			if err != nil {
				return err
			}
			if saved.Reason != "" {
				f.set(skipEntry(saved), "skip", track, ad.key())
			}
		}
		listed, err := s.SkippedAds(track)
		if err != nil {
			return err
		}
		for _, ad := range listed {
			f.set(skipEntry(ad), "skip listed", track, ad.AdKey)
		}
		if paused[track] {
			f.set("paused", "paused", track)
		}
		preferences, err := s.SearchPreferences(track)
		if err != nil {
			return err
		}
		values, err := json.Marshal(preferences.Effective)
		if err != nil {
			return err
		}
		var categories map[string]json.RawMessage
		if err := json.Unmarshal(values, &categories); err != nil {
			return err
		}
		// Only what this scope holds itself, not what it takes from elsewhere.
		for category, saved := range preferences.Saved {
			if saved {
				f.set("saved "+canonical(categories[category]), "preference", track, category)
			}
		}
		if track == "" {
			continue
		}
		p, err := s.TrackPositioning(track)
		if err != nil {
			return err
		}
		if p.Emphasis+p.Tone+p.Restrictions != "" {
			f.set(entry(p.Emphasis, p.Tone, p.Restrictions), "positioning", track)
		}
	}
	return nil
}

// shownKept reads what was deleted, and the resume an Owner brought to start their Profile.
func shownKept(s *store.Store, f facts) error {
	items, err := s.DeletedItems()
	if err != nil {
		return err
	}
	for _, item := range items {
		f.set(entry(item.Kind, item.Name, item.Actor, item.DeletedAt), "deleted", strconv.FormatInt(item.ID, 10))
	}
	onboarding, err := s.Onboarding()
	if err != nil {
		return err
	}
	f.set(onboarding.Name, "onboarding", "resume")
	f.set(onboarding.Draft, "onboarding", "draft")
	f.set(onboarding.Question, "onboarding", "question")
	for _, source := range onboarding.Sources {
		name, data, err := s.ResumeSource(source.ID)
		if err != nil {
			return err
		}
		f.set(entry(name, sum(data)), "resumesource", strconv.FormatInt(source.ID, 10))
	}
	cvFile, err := s.Attached(store.CVSlot())
	if err != nil {
		return err
	}
	if cvFile != nil {
		file, _, err := s.OpenAttached(store.CVSlot())
		if err != nil {
			return err
		}
		data, err := io.ReadAll(file)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
		f.set(entry(cvFile.Name, sum(data)), "attachedcv", "general")
	}
	return nil
}

// shownChoices reads the choices only an Owner makes, and the settings' history.
func shownChoices(s *store.Store, f facts) error {
	modes, err := s.GuardrailModes()
	if err != nil {
		return err
	}
	for name, mode := range modes {
		f.set(string(mode), "guardrail", string(name))
	}
	links, _, err := s.TrustedLinks()
	if err != nil {
		return err
	}
	for _, link := range links {
		f.add(link, "trustedlinks")
	}
	history, err := s.SettingHistory()
	if err != nil {
		return err
	}
	for _, v := range history {
		f.add(entry(v.Version, v.Key, canonical(v.Value), v.Actor, v.At), "settinghistory")
	}
	return nil
}

func relative(s *store.Store, folder string) string {
	rel, err := filepathRel(s.Root(), folder)
	if err != nil {
		return folder
	}
	return rel
}
