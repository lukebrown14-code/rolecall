package upgrade

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The product has more than one way to read some records. shownFacts takes one of them; the
// others are checked here against the same original, so that none can drop a value unseen.

func readerDifferences(original Original, root, backup string) (found []string) {
	s, err := store.Open(root)
	if err != nil {
		return []string{"V1 cannot read the Workspace: " + err.Error()}
	}
	defer func() {
		if err := s.Close(); err != nil {
			found = append(found, err.Error())
		}
	}()
	c := &check{s: s, original: original}
	for _, read := range []func() error{
		c.firstOpen(backup), c.folders, c.applications, c.profile, c.roles, c.settings, c.sweeps,
	} {
		if err := read(); err != nil {
			c.found = append(c.found, "V1 cannot read the Workspace: "+err.Error())
		}
	}
	return c.found
}

type check struct {
	s        *store.Store
	original Original
	found    []string
}

// same names the reader when what it gives, got, is not what the original holds, want.
func (c *check) same(reader string, got, want any) {
	a, errA := json.Marshal(got)
	b, errB := json.Marshal(want)
	if errA != nil || errB != nil {
		c.found = append(c.found, reader+": cannot be compared")
		return
	}
	if canonical(a) != canonical(b) {
		c.found = append(c.found, reader+" gives "+shortened(canonical(a), canonical(b))+", was "+shortened(canonical(b), canonical(a)))
	}
}

func (c *check) firstOpen(backup string) func() error {
	return func() error {
		first := c.s.FirstOpenBackup()
		if !sameFolder(first.Backup, backup) || first.Gone || len(first.Differs) > 0 {
			c.found = append(c.found, fmt.Sprintf("FirstOpenBackup gives %+v, not the backup that is restored", first))
		}
		return nil
	}
}

func sameFolder(a, b string) bool {
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// folders refuses a folder the product cannot use, unless it held nothing to use before: an
// empty job ad.
func (c *check) folders() error {
	broken, err := c.s.BrokenFolders()
	for _, b := range broken {
		// A folder an import leaves out is still named to the Owner as no Application.
		leftOut := strings.HasPrefix(b.Problem, "no meta.yml") && slices.Contains(strings.Split(c.original.facts["importnote/folders"], "\n"), b.Folder)
		if !leftOut && (b.Problem != "jd.md is empty" || c.original.files[b.Folder+"/jd.md"] != emptyContent) {
			c.found = append(c.found, "BrokenFolders names "+b.Folder+": "+b.Problem)
		}
	}
	return err
}

// applications checks the readers of one Application, and those that count over them all.
func (c *check) applications() error {
	var folders []string
	uses := map[string]int{}
	for name := range c.original.facts {
		if rel, ok := strings.CutPrefix(name, "application/"); ok {
			if rel, ok = strings.CutSuffix(rel, "/title"); ok {
				folders = append(folders, rel)
				uses[c.original.facts["application/"+rel+"/track"]]++
			}
		}
	}
	slices.Sort(folders)
	got, err := c.s.TrackUseAll()
	if err != nil {
		return err
	}
	c.same("TrackUseAll", got, uses)
	for _, rel := range folders {
		folder := filepath.Join(c.s.Root(), filepath.FromSlash(rel))
		a, err := c.s.ScanFolder(folder)
		if err != nil {
			return err
		}
		if a == nil {
			c.found = append(c.found, "ScanFolder does not find "+rel)
			continue
		}
		read := facts{}
		applicationFields(read, rel, *a)
		read.set(string(a.Status), "status", rel)
		if err := shownReadiness(c.s, read, rel, *a); err != nil {
			return err
		}
		want := facts{}
		for name, value := range c.original.facts {
			if slices.Contains([]string{"application", "assessment", "interest", "status", "attachment", "export", "attached"}, kind(name)) &&
				(strings.Contains(name+"/", "/"+rel+"/")) {
				want[name] = value
			}
		}
		c.same("ScanFolder of "+rel, read, want)
		if address := c.original.facts["application/"+rel+"/url"]; address != "" {
			apps, err := c.s.FindByURL(address)
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(apps, func(a store.Application) bool { return sameFolder(a.Folder, folder) }) {
				c.found = append(c.found, "FindByURL does not find "+rel)
			}
		}
		versioned, err := c.s.VersionedFiles(folder)
		if err != nil {
			return err
		}
		want = facts{}
		for name := range c.original.facts {
			if file, ok := strings.CutPrefix(name, "history/"+rel+"/"); ok && file != "record.json" && file != "notes.md" {
				want.set("yes", file)
			}
		}
		read = facts{}
		for _, name := range versioned {
			read.set("yes", name)
		}
		c.same("VersionedFiles of "+rel, read, want)
		for _, document := range []string{store.AttachedResume, store.AttachedCoverLetter} {
			slot := rel + "/attached/" + document + "/"
			same, err := c.s.SameAsSent(folder, document)
			if err != nil {
				return err
			}
			want := false
			for name, content := range c.original.files {
				if file, ok := strings.CutPrefix(name, slot); ok && file != "" && c.original.files[rel+"/sent/attached/"+document+"/"+file] == content {
					want = true
				}
			}
			c.same("SameAsSent of "+rel+" "+document, same, want)
		}
	}
	return nil
}

func (c *check) profile() error {
	files, err := c.s.ProfileFiles()
	if err != nil {
		return err
	}
	read, want := map[string]string{}, map[string]string{}
	for _, f := range files {
		read[f.Name] = shownText([]byte(f.Body))
	}
	for _, name := range store.ProfileDocuments() {
		want[name] = shownText([]byte(c.original.facts["profile/"+name]))
	}
	c.same("ProfileFiles", read, want)

	// The newest version of each record says its fact, unless it was removed.
	newest := map[string][]any{}
	recorded := false
	for name, history := range c.original.facts {
		record, ok := strings.CutPrefix(name, "profilehistory/")
		if !ok {
			continue
		}
		for line := range strings.Lines(history) {
			var values []any
			if err := json.Unmarshal([]byte(line), &values); err != nil {
				return err
			}
			if values[1] == "evidence" {
				newest[record], recorded = values, true
			}
		}
	}
	var texts []string
	for _, record := range slices.SortedFunc(maps.Keys(newest), func(a, b string) int {
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)
		return x - y
	}) {
		if newest[record][4] != true {
			texts = append(texts, fmt.Sprint(newest[record][3]))
		}
	}
	current, err := c.s.CurrentEvidence()
	if err != nil {
		return err
	}
	var got []string
	for _, v := range current {
		got = append(got, v.Text)
	}
	slices.Sort(got)
	sorted := slices.Sorted(slices.Values(texts))
	c.same("CurrentEvidence", got, sorted)
	document, err := c.s.DocumentEvidence()
	if err != nil {
		return err
	}
	c.same("DocumentEvidence", document, strings.Join(texts, "\n"))
	begun, err := c.s.ProfileBegun()
	if err != nil {
		return err
	}
	c.same("ProfileBegun", begun, recorded || strings.TrimSpace(c.original.facts["profile/master-profile.md"]) != "")
	return nil
}

// catalogue is the original role catalogue's roles, by ID, without those of paused Tracks
// when active.
func (c *check) catalogue(active bool) (map[string]map[string]any, error) {
	var catalogue struct{ Roles []map[string]any }
	if text := c.original.facts["roles"]; text != "" {
		if err := json.Unmarshal([]byte(text), &catalogue); err != nil {
			return nil, err
		}
	}
	roles := map[string]map[string]any{}
	for _, role := range catalogue.Roles {
		if active && c.original.facts["paused/"+fmt.Sprint(role["track"])] != "" {
			continue
		}
		roles[fmt.Sprint(role["id"])] = role
	}
	return roles, nil
}

func (c *check) roles() error {
	roles, err := c.s.TargetRoles()
	if err != nil {
		return err
	}
	read := map[string]store.TargetRole{}
	for _, r := range roles {
		r.Revision = ""
		read[r.ID] = r
	}
	want, err := c.catalogue(false)
	if err != nil {
		return err
	}
	c.same("TargetRoles", read, want)

	data, _, err := c.s.ActiveRoleCatalogue()
	if err := absent(err); err != nil {
		return err
	}
	var active struct{ Roles []map[string]any }
	if len(data) > 0 {
		if err := json.Unmarshal(data, &active); err != nil {
			return err
		}
	}
	got := map[string]map[string]any{}
	for _, role := range active.Roles {
		got[fmt.Sprint(role["id"])] = role
	}
	if want, err = c.catalogue(true); err != nil {
		return err
	}
	c.same("ActiveRoleCatalogue", got, want)

	sweep, err := c.s.ReadSweepCatalogue()
	if err := absent(err); err != nil {
		return err
	}
	paused := map[string]bool{}
	for name := range c.original.facts {
		if track, ok := strings.CutPrefix(name, "paused/"); ok {
			paused[track] = true
		}
	}
	c.same("ReadSweepCatalogue's Tracks", sweep.Tracks, c.tracks())
	c.same("ReadSweepCatalogue's paused Tracks", sweep.Paused, paused)
	return nil
}

func (c *check) tracks() []string {
	if c.original.facts["tracks"] == "" {
		return nil
	}
	return strings.Split(c.original.facts["tracks"], "\n")
}

// setting decodes the original value of one key of the settings, when there is one.
func (c *check) setting(key string, into any) (bool, error) {
	text := c.original.facts["setting/"+key]
	if text == "" {
		return false, nil
	}
	return true, json.Unmarshal([]byte(text), into)
}

// settings checks the typed readings of the settings, which each parse the values again.
func (c *check) settings() error {
	ws, err := c.s.Settings()
	if err != nil {
		return err
	}
	var dropped []string
	var blockers int
	sweep, err := c.s.SweepSettings(func(configured []any, drop []string) (store.BlockerMatcher, error) {
		blockers, dropped = len(configured), drop
		return func(string) []string { return nil }, nil
	})
	if err != nil {
		return err
	}
	c.same("Settings().Tracks", ws.Tracks, c.tracks())
	c.same("SweepSettings().Tracks", sweep.Tracks, c.tracks())

	var area struct {
		Places    []string `json:"places"`
		Remote    string   `json:"remote"`
		Preferred string   `json:"preferred_place"`
	}
	if ok, err := c.setting("search_area", &area); err != nil {
		return err
	} else if ok {
		c.same("Settings()'s search area", []any{ws.Places, ws.Remote, ws.PreferredPlace}, []any{area.Places, area.Remote, area.Preferred})
		c.same("SweepSettings()'s search area", []any{sweep.Places, sweep.Remote, sweep.PreferredPlace}, []any{area.Places, area.Remote, area.Preferred})
	}
	for key, got := range map[string]int{
		"letterWordCap": ws.LetterWordCap, "letterWordMin": ws.LetterWordMin, "keySkillsMin": ws.KeySkillsMin,
		"keySkillsMax": ws.KeySkillsMax, "resumePageTarget": ws.ResumePageTarget,
	} {
		var want int
		if ok, err := c.setting(key, &want); err != nil {
			return err
		} else if ok {
			c.same("Settings()'s "+key, got, want)
		}
	}
	var preset string
	if ok, err := c.setting("templatePreset", &preset); err != nil {
		return err
	} else if ok {
		c.same("Settings().TemplatePreset", ws.TemplatePreset, preset)
	}
	var rules struct {
		Posting  int               `json:"max_posting_age_days"`
		Expiry   int               `json:"expiry_warning_days"`
		Labels   map[string]string `json:"ambiguous_age_labels"`
		Most     map[string]int    `json:"max_applicants"`
		Contract int               `json:"max_contract_months"`
	}
	if ok, err := c.setting("search_rules", &rules); err != nil {
		return err
	} else if ok {
		c.same("Settings().Rules", ruleValues(ws.Rules), []any{rules.Posting, rules.Expiry, rules.Labels, rules.Most, rules.Contract})
	}
	var visa struct {
		Sponsorship bool `json:"needs_sponsorship"`
		Contract    int  `json:"max_contract_months"`
	}
	if ok, err := c.setting("visa", &visa); err != nil {
		return err
	} else if ok {
		c.same("Settings().Visa", []any{ws.Visa.NeedsSponsorship, ws.Visa.MaxContractMonths}, []any{visa.Sponsorship, visa.Contract})
	}
	var rates map[string]float64
	if ok, err := c.setting("pay_fx", &rates); err != nil {
		return err
	} else if ok {
		c.same("Settings().PayFX", ws.PayFX, rates)
	}
	var configured []any
	if _, err := c.setting("blockers", &configured); err != nil {
		return err
	}
	c.same("SweepSettings()'s blockers", blockers, len(configured))
	c.same("Settings().Blockers", ws.Blockers, len(configured))
	var drop []string
	if _, err := c.setting("drop_default_blockers", &drop); err != nil {
		return err
	}
	c.same("SweepSettings()'s dropped blockers", dropped, drop)
	var sources []map[string]any
	if _, err := c.setting("sources", &sources); err != nil {
		return err
	}
	listed, swept := make([]any, len(ws.SourceList)), make([]any, len(sweep.Sources))
	for i, source := range ws.SourceList {
		listed[i] = source
	}
	for i, source := range sweep.Sources {
		swept[i] = source.Source
		// The Sweep folds a Source's own rules into its Rules, checked below.
		if i < len(sources) {
			own, _ := sources[i]["rules"].(map[string]any)
			if age, ok := own["max_posting_age_days"].(float64); ok {
				c.same("SweepSettings().Rules.SourceAge", sweep.Rules.SourceAge[strings.ToLower(source.Name)], int(age))
			}
		}
	}
	without := make([]map[string]any, len(sources))
	for i, source := range sources {
		without[i] = maps.Clone(source)
		delete(without[i], "rules")
	}
	if err := c.sources("Settings().SourceList", listed, sources); err != nil {
		return err
	}
	if err := c.sources("SweepSettings().Sources", swept, without); err != nil {
		return err
	}
	var rule struct {
		Most map[string]int `json:"max_applicants"`
	}
	if _, err := c.setting("search_rules", &rule); err != nil {
		return err
	}
	// The Sweep's rules name each Source in lower case, and a Source's own rule wins.
	most := map[string]int{}
	for name, n := range rule.Most {
		most[strings.ToLower(name)] = n
	}
	for _, source := range sources {
		own, _ := source["rules"].(map[string]any)
		if n, ok := own["max_applicants"].(float64); ok {
			most[strings.ToLower(fmt.Sprint(source["name"]))] = int(n)
		}
	}
	c.same("SweepSettings().Rules.MaxApplicants", sweep.Rules.MaxApplicants, most)
	c.same("SweepSettings()'s other rules", []any{sweep.Rules.MaxPostingAgeDays, sweep.Rules.ExpiryWarningDays, sweep.Rules.AmbiguousAgeLabels, sweep.Rules.MaxContractMonths},
		[]any{ws.Rules.MaxPostingAgeDays, ws.Rules.ExpiryWarningDays, ws.Rules.AmbiguousAgeLabels, ws.Rules.MaxContractMonths})
	raw, err := c.s.SourcesRaw()
	if err != nil {
		return err
	}
	c.same("SourcesRaw", canonical(raw), c.original.facts["setting/sources"])
	omit := map[string][]string{}
	if _, err := c.setting("contactOmit", &omit); err != nil {
		return err
	}
	for _, track := range c.tracks() {
		got, err := c.s.ContactOmit(track)
		if err != nil {
			return err
		}
		c.same("ContactOmit of "+track, got, omit[track])
	}
	return nil
}

// sweeps checks the records of searches, which are files.
func (c *check) sweeps() error {
	var got, want []string
	for _, data := range c.s.ManualSweeps() {
		got = append(got, sum(data))
	}
	for _, name := range slices.Sorted(maps.Keys(c.original.files)) {
		if path.Dir(name) == "jobs/manual-sweeps" && path.Ext(name) == ".json" {
			want = append(want, c.original.files[name])
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	c.same("ManualSweeps", got, want)
	var report []byte
	for offset := int64(0); ; {
		data, next, err := c.s.ReadSweepReport(offset, 1<<16)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return err
		}
		report = append(report, data...)
		if next == 0 {
			break
		}
		offset = next
	}
	if want, ok := c.original.files["jobs/sweep-candidates.md"]; ok {
		c.same("ReadSweepReport", sum(report), want)
	}
	return nil
}

// positionProblems is each row an import put at another place than the files give it: a
// list can keep its order and still be numbered so that the next entry cannot be added.
func positionProblems(original Original, root string, exactly func(what, statement string, want []string)) {
	var tracks, contacts, statuses []string
	for i, name := range strings.Split(original.facts["tracks"], "\n") {
		if name != "" {
			tracks = append(tracks, entry(name, strconv.Itoa(i)))
		}
	}
	for name, lines := range original.facts {
		rel, isContacts := strings.CutSuffix(name, "/contacts")
		if !isContacts {
			var isStatuses bool
			if rel, isStatuses = strings.CutSuffix(name, "/statuses"); !isStatuses {
				continue
			}
		}
		rel, ok := strings.CutPrefix(rel, "application/")
		if !ok {
			continue
		}
		i := 0
		for line := range strings.Lines(lines) {
			var values []any
			if json.Unmarshal([]byte(line), &values) != nil {
				continue
			}
			if isContacts {
				contacts = append(contacts, entry(rel, strconv.Itoa(i), fmt.Sprint(values[0])))
			} else {
				statuses = append(statuses, entry(rel, strconv.Itoa(i+1), fmt.Sprint(values[0])))
			}
			i++
		}
	}
	exactly("tracks", "SELECT name,position FROM tracks", tracks)
	exactly("application_contacts", "SELECT a.folder,c.position,c.name FROM application_contacts c JOIN applications a ON a.id=c.application_id", contacts)
	exactly("status_history", "SELECT a.folder,h.seq,h.status FROM status_history h JOIN applications a ON a.id=h.application_id", statuses)

	var catalogue struct {
		Roles []struct {
			ID     string
			Titles []string
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "jobs", "roles.json")); err == nil {
		if err := json.Unmarshal(data, &catalogue); err != nil {
			exactly("target_roles", "SELECT 1", []string{err.Error()})
		}
	}
	var roles, titles []string
	for i, role := range catalogue.Roles {
		roles = append(roles, entry(role.ID, strconv.Itoa(i)))
		for j, title := range role.Titles {
			titles = append(titles, entry(role.ID, strconv.Itoa(j), title))
		}
	}
	exactly("target_roles", "SELECT json_extract(attributes,'$.id'),position FROM target_roles", roles)
	exactly("role_aliases", "SELECT json_extract(r.attributes,'$.id'),a.position,a.title FROM role_aliases a JOIN target_roles r ON r.id=a.role_id", titles)

	// The sections of a Profile file are numbered from 0 with no gap.
	var documents []string
	for name := range original.files {
		if rest, ok := strings.CutPrefix(name, "profile/"); ok && !strings.HasSuffix(name, "/") {
			documents = append(documents, entry(rest, "0", "-1"))
		}
	}
	exactly("profile_sections", "SELECT document,min(position),max(position)-count(*) FROM profile_sections GROUP BY document", documents)

	exactly("setting_items", "SELECT preference,position,coalesce(name,'') FROM setting_items", settingItems(root))
}

// settingItems are the entries of the settings an import keeps a row for each, in the order
// workspace.json gives them.
func settingItems(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, "workspace.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var values map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(data, &values)
	}
	if err != nil {
		return []string{err.Error()}
	}
	var found []string
	for _, key := range []string{"search_area", "search_rules", "sources"} {
		d := json.NewDecoder(bytes.NewReader(values[key]))
		open, err := d.Token()
		if err != nil {
			continue // not set
		}
		for i := 0; d.More(); i++ {
			name := ""
			if open == json.Delim('{') {
				token, err := d.Token()
				if err != nil {
					return []string{err.Error()}
				}
				name = fmt.Sprint(token)
			}
			var value json.RawMessage
			if err := d.Decode(&value); err != nil {
				return []string{err.Error()}
			}
			found = append(found, entry(key, strconv.Itoa(i), name))
		}
	}
	return found
}

func ruleValues(r store.SearchRules) []any {
	return []any{r.MaxPostingAgeDays, r.ExpiryWarningDays, r.AmbiguousAgeLabels, r.MaxApplicants, r.MaxContractMonths}
}

// sources compares each Source a reader gives, key by key, with what the Owner set. A reader
// fills in keys the Owner left out.
func (c *check) sources(reader string, got []any, want []map[string]any) error {
	if len(got) != len(want) {
		c.found = append(c.found, fmt.Sprintf("%s gives %d Sources, and there were %d", reader, len(got), len(want)))
		return nil
	}
	for i, source := range got {
		data, err := json.Marshal(source)
		if err != nil {
			return err
		}
		var values map[string]any
		if err := json.Unmarshal(data, &values); err != nil {
			return err
		}
		for _, key := range slices.Sorted(maps.Keys(want[i])) {
			c.same(fmt.Sprintf("%s's %s of Source %d", reader, key, i), values[key], want[i][key])
		}
	}
	return nil
}
