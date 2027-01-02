package upgrade

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// database reads what an Owner typed into the old release's database and the files it names,
// by SQL of its own. It reads the same names as shownFacts.
func (r *reader) database() error {
	db, err := readOnly(r.root)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	r.db = db
	r.applications()
	r.documents()
	r.profile()
	r.settings()
	r.events()
	r.search()
	r.kept()
	r.cvs()
	r.submissionRows()
	r.forms()
	r.deletedItems()
	r.ready()
	return r.err
}

// reader collects facts from an old release's Workspace. The first error stops it.
type reader struct {
	root  string
	db    *sql.DB
	facts facts
	// version is the database's schema version.
	version int
	// written is what Original.written holds.
	written map[string][]string
	// draftNewer, deleted and submissions are what Original holds by these names.
	draftNewer  map[string]bool
	deleted     []deleted
	submissions []submission
	err         error
}

// each calls read with every row of statement, each value as text. NULL is "".
func (r *reader) each(statement string, read func(v []string)) {
	if r.err != nil {
		return
	}
	rows, err := query(r.db, statement)
	if err != nil {
		r.err = err
		return
	}
	for _, row := range rows {
		values := make([]string, len(row))
		for i, value := range row {
			switch v := value.(type) {
			case nil:
			case []byte:
				values[i] = string(v)
			case float64:
				values[i] = strconv.FormatFloat(v, 'f', -1, 64)
			default:
				values[i] = fmt.Sprint(v)
			}
		}
		read(values)
	}
}

// has reports whether the database has table, which an older release may not have had.
func (r *reader) has(table string) (found bool) {
	r.each("SELECT 1 FROM sqlite_schema WHERE name='"+table+"'", func([]string) { found = true })
	return found
}

// file is a file of the Workspace, or nil and false when it is not there.
func (r *reader) file(rel string) ([]byte, bool) {
	data, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(rel)))
	if err != nil {
		if !os.IsNotExist(err) && r.err == nil {
			r.err = err
		}
		return nil, false
	}
	return data, true
}

func (r *reader) applications() {
	const fields = "title company url aggregator_url closes fit posted posted_label applicants source filter_reason filter_note " +
		"filter_overruled followed_up close_reason cover_letter_requirement location work_arrangement recruiter employment_type " +
		"term_months extension sponsorship pay_min pay_max pay_unit currency closes_unclear jd_completeness added_by search_query " +
		"listing listing_checked salary_expected salary_basis salary_stated_as offer_pay resume_only"
	names := strings.Fields(fields)
	columns, corrects := "a."+strings.Join(names, ",a."), "h.corrects"
	if r.version < offerVersion {
		columns, corrects = strings.Replace(columns, "a.offer_pay", "NULL", 1), "NULL"
	}
	r.each("SELECT a.folder,t.name,a.next_at,a.next_what,"+columns+
		" FROM applications a JOIN tracks t ON t.id=a.track_id", func(v []string) {
		rel := v[0]
		set := func(field, value string) { r.facts.set(value, "application", rel, field) }
		set("track", v[1])
		if v[2] != "" {
			set("next_step", entry(v[2], v[3]))
		}
		for i, name := range names {
			value := v[4+i]
			switch name {
			case "filter_overruled", "closes_unclear":
				if value == "1" || value == "true" {
					set(name, "true")
				}
			case "resume_only":
			case "cover_letter_requirement":
				// Without one, the older resume_only says it.
				if legacy := v[4+len(names)-1]; value == "" && legacy != "" {
					value = map[bool]string{true: "omitted", false: "requested"}[legacy == "1" || legacy == "true"]
				}
				set(name, value)
			default:
				set(name, value)
			}
		}
		// The folder's own files.
		for _, name := range documentNames {
			if data, ok := r.file(rel + "/" + name); ok {
				r.facts.set(sum(data), "document", rel, name)
			}
		}
		if data, ok := r.file(rel + "/notes.md"); ok {
			r.facts.set(shownText(data), "notes", rel)
		}
		r.sent(rel)
	})
	r.each("SELECT a.folder,c.name,c.role,c.email,c.url FROM application_contacts c JOIN applications a ON a.id=c.application_id ORDER BY c.application_id,c.position", func(v []string) {
		r.facts.add(entry(v[1], v[2], v[3], v[4]), "application", v[0], "contacts")
	})
	r.each("SELECT a.folder,h.status,h.at,h.approx,"+corrects+" FROM status_history h JOIN applications a ON a.id=h.application_id ORDER BY h.application_id,h.seq", func(v []string) {
		r.facts.add(entry(v[1], v[2], v[3] == "1" || v[3] == "true", v[4]), "application", v[0], "statuses")
	})
	r.each("SELECT a.folder,fit_level,fit_evidence,transferable_skills,gaps,uncertainty,predicted_interest,interest_reasoning,owner_interest FROM application_assessments s JOIN applications a ON a.id=s.application_id", func(v []string) {
		r.facts.set(assessment(v[1], v[2], v[3], v[4], v[5], v[6], v[7]), "assessment", v[0])
		r.facts.set(v[8], "interest", v[0])
	})
}

// sent is every file of the Application's sent/ folder, and what its manifest.yml says.
func (r *reader) sent(rel string) {
	if data, ok := r.file(rel + "/sent/manifest.yml"); ok {
		if err := manifest(r.facts, rel, data); err != nil {
			r.err = errorsFirst(r.err, fmt.Errorf("%s/sent/manifest.yml: %w", rel, err))
		}
	}
	_ = filepath.WalkDir(filepath.Join(r.root, filepath.FromSlash(rel), "sent"), func(name string, entry os.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || entry.Name() == "manifest.yml" {
			return nil //nolint:nilerr // A folder with no sent/ has nothing sent.
		}
		file, err := filepathRel(filepath.Join(r.root, filepath.FromSlash(rel)), name)
		if err != nil {
			return err
		}
		if data, ok := r.file(path.Join(rel, file)); ok {
			r.facts.set(sum(data), "sent", rel, file)
		}
		return nil
	})
}

func (r *reader) documents() {
	r.each("SELECT a.folder,v.name,v.actor,v.reason,v.recorded,coalesce(v.attachment_name,''),a.id,lower(hex(v.digest)) FROM document_versions v JOIN applications a ON a.id=v.application_id ORDER BY v.id", func(v []string) {
		data, ok := r.file(".versions/" + v[6] + "/" + v[7])
		if !ok && r.err == nil {
			r.err = fmt.Errorf("%s: the content of a version of %s is missing", v[0], v[1])
		}
		kept := sum(data)
		if v[1] == "record.json" {
			kept = canonical(data)
		}
		r.facts.add(entry(v[2], v[3], v[4], v[5], kept), "history", v[0], v[1])
	})
}

func (r *reader) profile() {
	sections := map[string]string{}
	var order []string
	r.each("SELECT document,content FROM profile_sections ORDER BY document,position", func(v []string) {
		if _, ok := sections[v[0]]; !ok {
			order = append(order, v[0])
		}
		sections[v[0]] += v[1]
	})
	for _, name := range order {
		r.facts.set(sections[name], "profile", name)
		if name == "form-answers.yml" {
			r.err = errorsFirst(r.err, formAnswers(r.facts, []byte(sections[name])))
		}
		if name == "master-profile.md" {
			for field, value := range contactTable(sections[name]) {
				r.facts.set(value, "contact", field)
			}
		}
	}
	r.each("SELECT p.id,p.record,r.kind,coalesce(r.document,''),coalesce(p.content,''),p.content IS NULL,p.source,p.actor,p.application,p.reason,p.created FROM profile_versions p JOIN profile_records r ON r.id=p.record ORDER BY p.id", func(v []string) {
		id, _ := strconv.ParseInt(v[0], 10, 64)
		r.facts.add(entry(id, v[2], v[3], v[4], v[5] == "1", v[6], v[7], v[8], v[9], v[10]), "profilehistory", v[1])
		if v[3] != "" {
			r.facts.add(entry(sum([]byte(v[4]))), "profileversion", v[3])
		}
	})
}

func (r *reader) settings() {
	var tracks []string
	r.each("SELECT name FROM tracks ORDER BY position", func(v []string) { tracks = append(tracks, v[0]) })
	r.facts.set(strings.Join(tracks, "\n"), "tracks")

	items := map[string][][2]string{}
	r.each("SELECT preference,coalesce(name,''),value FROM setting_items ORDER BY preference,position", func(v []string) {
		items[v[0]] = append(items[v[0]], [2]string{v[1], v[2]})
	})
	r.each("SELECT name,value FROM preferences", func(v []string) {
		name, value := v[0], v[1]
		if held := items[name]; len(held) > 0 {
			if value == "[]" {
				list := make([]json.RawMessage, len(held))
				for i, item := range held {
					list[i] = json.RawMessage(item[1])
				}
				b, err := json.Marshal(list)
				value, r.err = string(b), errorsFirst(r.err, err)
			} else {
				object := map[string]json.RawMessage{}
				for _, item := range held {
					object[item[0]] = json.RawMessage(item[1])
				}
				b, err := json.Marshal(object)
				value, r.err = string(b), errorsFirst(r.err, err)
			}
		}
		switch name {
		case "tracks", "schema":
		case "ai_guardrails":
			var modes map[string]string
			r.err = errorsFirst(r.err, json.Unmarshal([]byte(value), &modes))
			for guardrail, mode := range modes {
				r.facts.set(mode, "guardrail", guardrail)
			}
		case "trusted_links":
			var links []string
			r.err = errorsFirst(r.err, json.Unmarshal([]byte(value), &links))
			for _, link := range links {
				r.facts.add(link, "trustedlinks")
			}
		case "source_confirmations":
			confirmed := map[string]json.RawMessage{}
			r.err = errorsFirst(r.err, json.Unmarshal([]byte(value), &confirmed))
			for source, c := range confirmed {
				r.facts.set(canonical(c), "source confirmed", source)
			}
		case "source_reads":
			boards := map[string]map[string]json.RawMessage{}
			r.err = errorsFirst(r.err, json.Unmarshal([]byte(value), &boards))
			for platform, targets := range boards {
				for target, read := range targets {
					r.facts.set(canonical(read), "board read", platform, target)
				}
			}
		case "settings_history":
			var history []struct {
				Version        int64
				Key, Actor, At string
				Value          json.RawMessage
			}
			r.err = errorsFirst(r.err, json.Unmarshal([]byte(value), &history))
			for _, h := range history {
				r.facts.add(entry(h.Version, h.Key, canonical(h.Value), h.Actor, h.At), "settinghistory")
			}
		default:
			if !strings.HasPrefix(name, "first_open_backup") {
				r.facts.set(canonical([]byte(value)), "setting", name)
			}
		}
	})
	// A guardrail with no choice of the Owner's asks.
	for _, guardrail := range guardrails {
		if _, ok := r.facts["guardrail/"+guardrail]; !ok {
			r.facts.set("ask", "guardrail", guardrail)
		}
	}
	r.roles()
}

// roles is the role catalogue, as jobs/roles.json would hold it.
func (r *reader) roles() {
	catalogue := map[string]any{}
	r.each("SELECT metadata FROM role_catalogue", func(v []string) {
		r.err = errorsFirst(r.err, json.Unmarshal([]byte(v[0]), &catalogue))
	})
	var roles []any
	r.each("SELECT r.id,t.name,r.attributes FROM target_roles r JOIN tracks t ON t.id=r.track_id ORDER BY r.position", func(v []string) {
		role := map[string]any{}
		r.err = errorsFirst(r.err, json.Unmarshal([]byte(v[2]), &role))
		role["track"] = v[1]
		var titles []any
		r.each("SELECT title FROM role_aliases WHERE role_id="+v[0]+" ORDER BY position", func(t []string) { titles = append(titles, t[0]) })
		role["titles"] = titles
		roles = append(roles, role)
	})
	if len(catalogue) == 0 && len(roles) == 0 {
		return
	}
	catalogue["roles"] = roles
	b, err := json.Marshal(catalogue)
	r.err = errorsFirst(r.err, err)
	r.facts.set(canonical(b), "roles")
}

func (r *reader) events() {
	r.each("SELECT a.folder,e.id,v.revision,v.kind,v.title,v.at,v.place,v.contacts,v.notes,v.deadline,v.outcome,v.next_step FROM application_event_revisions v JOIN application_events e ON e.id=v.event_id JOIN applications a ON a.id=e.application_id ORDER BY e.id,v.revision", func(v []string) {
		revision, _ := strconv.ParseInt(v[2], 10, 64)
		r.facts.add(entry(revision, v[3], v[4], v[5], v[6], v[7], v[8], v[9], v[10], v[11]), "event", v[0], v[1])
	})
	r.each("SELECT a.folder,p.event_id,p.event_revision,p.saved_at,p.practice,p.employer_questions FROM interview_preparation p JOIN application_events e ON e.id=p.event_id JOIN applications a ON a.id=e.application_id ORDER BY p.id", func(v []string) {
		revision, _ := strconv.ParseInt(v[2], 10, 64)
		r.facts.add(entry(revision, v[3], canonical([]byte(v[4])), canonical([]byte(v[5]))), "preparation", v[0], v[1])
	})
}

func (r *reader) search() {
	// A database from before schema 4 has no details, and must be shown as having none.
	details := "'','','','',''"
	if r.version >= skipDetailsVersion {
		details = "s.title,s.company,s.url,s.skipped_on,s.preferences_revision"
	}
	r.each("SELECT t.name,s.ad_key,s.reason,"+details+" FROM skipped_ads s JOIN tracks t ON t.id=s.track_id", func(v []string) {
		if !slices.ContainsFunc(skippedAds, func(ad skippedAd) bool { return ad.key() == v[1] }) {
			r.err = errorsFirst(r.err, fmt.Errorf("skipped ad %s: add the ad it is to skippedAds", v[1]))
		}
		kept := entry(v[2], v[3], v[4], v[5], v[6], v[7])
		r.facts.set(kept, "skip", v[0], v[1])
		r.facts.set(kept, "skip listed", v[0], v[1])
	})
	r.each("SELECT t.name FROM paused_tracks p JOIN tracks t ON t.id=p.track_id", func(v []string) { r.facts.set("paused", "paused", v[0]) })
	r.each("SELECT coalesce(t.name,''),p.category,coalesce(p.value,'') FROM search_preferences p LEFT JOIN tracks t ON t.id=p.track_id", func(v []string) {
		r.facts.set("saved "+canonical([]byte(v[2])), "preference", v[0], v[1])
	})
	r.each("SELECT coalesce(t.name,''),coalesce(d.minimum_fit,''),d.minimum_interest FROM discovery_thresholds d LEFT JOIN tracks t ON t.id=d.track_id", func(v []string) {
		value := map[string]string{"minimum_fit": v[1], "minimum_interest": v[2]}
		b, err := json.Marshal(value)
		r.err = errorsFirst(r.err, err)
		r.facts.set("saved "+canonical(b), "preference", v[0], "thresholds")
	})
	r.each("SELECT t.name,p.emphasis,p.tone,p.restrictions FROM track_positioning p JOIN tracks t ON t.id=p.track_id", func(v []string) {
		r.facts.set(entry(v[1], v[2], v[3]), "positioning", v[0])
	})
}

// firstQuestion is how this build words the first question of the Profile interview. It is
// Rolecall's own text, which no database keeps.
const firstQuestion = "What were your title and employer, and when did you start and finish? Give months and years if you know them. Years alone are fine. Say if you still work there or worked part-time."

func (r *reader) kept() {
	if r.has("deleted_items") {
		r.each("SELECT id,kind,name,actor,deleted_at FROM deleted_items", func(v []string) {
			r.facts.set(entry(v[1], v[2], v[3], v[4]), "deleted", v[0])
		})
	}
	var pending string
	r.each("SELECT coalesce(r.name,''),o.draft FROM onboarding o LEFT JOIN resume_sources r ON r.id=o.pending", func(v []string) {
		pending = v[0]
		r.facts.set(v[0], "onboarding", "resume")
		r.facts.set(v[1], "onboarding", "draft")
	})
	if pending == "" {
		// The next question of the Profile interview, which the answered topics give.
		answered := map[string]bool{}
		r.each("SELECT topic FROM interview_answers", func(v []string) { answered[v[0]] = true })
		for _, q := range [][2]string{
			{"role", firstQuestion},
			{"responsibilities", "What responsibilities did you personally handle in that role?"},
			{"outcome", "What outcome did you achieve, and how was it measured?"},
			{"skills", "Which skills did you use, and on what project?"},
			{"education", "What education or qualifications should we include?"},
		} {
			if !answered[q[0]] {
				r.facts.set(q[1], "onboarding", "question")
				break
			}
		}
	}
	r.each("SELECT id,name,path FROM resume_sources", func(v []string) {
		data, _ := r.file("resume-sources/" + v[2])
		r.facts.set(entry(v[1], sum(data)), "resumesource", v[0])
	})
}

func (r *reader) cvs() {
	entries, err := os.ReadDir(filepath.Join(r.root, "cv"))
	if err != nil {
		if !os.IsNotExist(err) {
			r.err = errorsFirst(r.err, err)
		}
		return
	}
	for _, e := range entries {
		name, isCV := strings.CutSuffix(e.Name(), ".md")
		if !e.Type().IsRegular() || !isCV || strings.HasPrefix(name, ".") {
			continue
		}
		if data, ok := r.file("cv/" + e.Name()); ok {
			r.facts.set(shownText(data), "cv", name, "body")
		}
		pdfs, _ := filepath.Glob(filepath.Join(r.root, "cv", "out", name, "*.pdf"))
		if len(pdfs) > 0 {
			r.facts.set(filepath.Base(pdfs[0]), "cv", name, "pdf")
			if data, ok := r.file("cv/out/" + name + "/" + filepath.Base(pdfs[0])); ok {
				r.facts.set(sum(data), "cvpdfbytes", name)
			}
			if r.newer("cv/"+e.Name(), "cv/out/"+name+"/"+filepath.Base(pdfs[0])) {
				r.facts.set("stale", "cvstale", name)
			}
		}
	}
	attached, _ := os.ReadDir(filepath.Join(r.root, "cv", "attached"))
	for _, e := range attached {
		if data, ok := r.file("cv/attached/" + e.Name()); ok && !strings.HasPrefix(e.Name(), ".") {
			r.facts.set(entry(e.Name(), sum(data)), "attachedcv", "general")
		}
	}
}

// submissionRows is each browser submission that is prepared, or waiting to be verified.
func (r *reader) submissionRows() {
	r.each("SELECT a.folder,b.state,b.attempt FROM browser_submissions b JOIN applications a ON a.id=b.application_id", func(v []string) {
		r.facts.set(entry(v[1], v[2]), "submission", v[0])
		r.submissions = append(r.submissions, submission{folder: v[0], state: v[1], attempt: v[2]})
	})
}

// forms is the record of each employer's form, which began with schema 5.
func (r *reader) forms() {
	if r.version < formsVersion {
		return
	}
	r.each("SELECT a.folder,f.revision,f.url,f.filled_at,f.blocked FROM application_forms f JOIN applications a ON a.id=f.application_id", func(v []string) {
		r.facts.set(entry(v[1], v[2], v[3], v[4]), "form", v[0])
		for i := range r.submissions {
			r.submissions[i].form = r.submissions[i].form || r.submissions[i].folder == v[0]
		}
	})
	r.each("SELECT a.folder,i.kind,i.text,i.answer_key,i.sensitive,i.answer,i.blank,i.ticked,i.not_kept,i.needs_answer "+
		"FROM application_form_items i JOIN applications a ON a.id=i.application_id ORDER BY i.application_id,i.position", func(v []string) {
		r.facts.add(entry(v[1], v[2], v[3], v[4], v[5], v[6], v[7], v[8], v[9]), "form", v[0], "items")
	})
	r.each("SELECT a.folder,f.document,f.name FROM application_form_files f JOIN applications a ON a.id=f.application_id ORDER BY f.application_id,f.document", func(v []string) {
		r.facts.add(entry(v[1], v[2]), "form", v[0], "files")
	})
}
