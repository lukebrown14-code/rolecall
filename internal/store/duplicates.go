package store

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	trailingParen  = regexp.MustCompile(`\s*\([^)]*\)\s*$`)
	nonAlnum       = regexp.MustCompile(`[^a-z0-9]+`)
	companySuffix  = regexp.MustCompile(`\b(pty|ltd|limited|inc|group|australia)\b`)
	titleNoise     = []string{"level", "the", "a", "an"}
	minJDHashChars = 200
)

// TitleKey is a title as a Likely duplicate compares it: a trailing "(…)" dropped,
// lower-cased, every run of non-alphanumerics a space, the words level, the, a and an
// dropped, single-spaced.
func TitleKey(title string) string {
	s := nonAlnum.ReplaceAllString(strings.ToLower(trailingParen.ReplaceAllString(title, "")), " ")
	words := slices.DeleteFunc(strings.Fields(s), func(w string) bool { return slices.Contains(titleNoise, w) })
	return strings.Join(words, " ")
}

// CompanyKey is a company as a Likely duplicate compares it: lower-cased, the words pty,
// ltd, limited, inc, group and australia dropped, non-alphanumerics a space, single-spaced.
func CompanyKey(company string) string {
	s := companySuffix.ReplaceAllString(strings.ToLower(company), " ")
	return strings.Join(strings.Fields(nonAlnum.ReplaceAllString(s, " ")), " ")
}

// JDHash is the sha256 of an ad's text lower-cased with whitespace collapsed, or "" when
// that text is under 200 characters: too short to tell two ads apart.
func JDHash(text string) string {
	s := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	if utf8.RuneCountInString(s) < minJDHashChars {
		return ""
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// employer is who an ad is for, as a Likely duplicate compares it: the company's key,
// or the recruiter's when no company is given, plus the recruiter's key.
type employer struct{ company, recruiter string }

func employerOf(company, recruiter string) employer {
	e := employer{CompanyKey(company), CompanyKey(recruiter)}
	if e.company == "" {
		e.company = e.recruiter
	}
	return e
}

// sameEmployer is two ads for one employer: the same company, or one side's company is
// the other's recruiter (an agency posting under its own name). Two employers that share
// only a recruiter are not the same.
func sameEmployer(a, b employer) bool {
	if a.company == "" || b.company == "" {
		return false
	}
	return a.company == b.company || a.company == b.recruiter || a.recruiter == b.company
}

// adKey is what a Likely duplicate compares of one ad.
type adKey struct {
	address, title, hash string
	posting              postingID
	who                  employer
}

func adKeyOf(company, recruiter, title, jdText, adURL string) adKey {
	key := adKey{title: TitleKey(title), hash: JDHash(jdText), who: employerOf(company, recruiter)}
	if u := WebURL(adURL); u != nil && !isSearchURL(u) {
		key.address = urlKey(u)
		key.posting = postingOf(u)
	}
	return key
}

func distinctPostings(a, b postingID) bool {
	return a.id != "" && b.id != "" && a.scope == b.scope && a.id != b.id
}

// sameAd is why the saved ad theirs looks like the ad wanted, or nil.
// An employer and title match can be ruled out by different IDs in the same scope.
func sameAd(wanted, theirs adKey) []string {
	var why []string
	if wanted.address != "" && theirs.address == wanted.address {
		why = append(why, "same ad URL")
	}
	if wanted.title != "" && theirs.title == wanted.title && sameEmployer(wanted.who, theirs.who) &&
		!distinctPostings(wanted.posting, theirs.posting) {
		why = append(why, "same employer and title")
	}
	if wanted.hash != "" && theirs.hash == wanted.hash {
		why = append(why, "same ad text")
	}
	return why
}

// adText is an Application's jd.md, or "" when there is none to read.
func adText(folder string) string {
	b, err := readRegular(filepath.Join(folder, jdFile))
	if err != nil {
		return ""
	}
	return string(b)
}

// LikelyDuplicates lists the Applications that look like the same ad: the same ad URL
// (URLKey, a search page excepted), an equal TitleKey for the same employer
// (sameEmployer), or the same JDHash. It reads each Application's jd.md only when jdText
// is long enough to hash.
func (s *Store) LikelyDuplicates(company, recruiter, title, jdText, adURL string) ([]Application, error) {
	apps, err := s.Scan()
	if err != nil {
		return nil, err
	}
	wanted := adKeyOf(company, recruiter, title, jdText, adURL)
	var out []Application
	for _, a := range apps {
		if a.Malformed != nil {
			continue
		}
		saved := savedAdOf(a)
		if saved.matches(wanted) {
			out = append(out, a)
		}
	}
	return out, nil
}

// DuplicateCheck holds the matching keys for one capture, discovery, import, or Sweep.
// A new request gets a fresh check, including confirmation after a preview.
type DuplicateCheck struct {
	store   *Store
	saved   []savedAd
	earlier []adKey
}

type savedAd struct {
	folder, listing string
	key             adKey
	readHash        bool
}

func savedAdOf(a Application) savedAd {
	return savedAd{folder: a.Folder, listing: listingKey(a.AggregatorURL), key: adKeyOf(a.Company, a.Recruiter, a.Title, "", a.URL)}
}

func (a *savedAd) matches(wanted adKey) bool {
	if len(sameAd(wanted, a.key)) > 0 {
		return true
	}
	if wanted.hash == "" {
		return false
	}
	if !a.readHash {
		a.key.hash = JDHash(adText(a.folder))
		a.readHash = true
	}
	return a.key.hash == wanted.hash
}

// Duplicate identifies a saved ad. An empty Folder means an earlier row or candidate.
type Duplicate struct {
	Folder      string
	FromListing bool
}

// DuplicateCheck defers the scan until a row needs checking. An import with
// only invalid rows or explicit overrides needs no scan.
func (s *Store) DuplicateCheck() *DuplicateCheck { return &DuplicateCheck{store: s} }

// RepeatCheck compares only what RememberCandidate adds, and nothing saved.
func RepeatCheck() *DuplicateCheck { return &DuplicateCheck{saved: []savedAd{}} }

func (c *DuplicateCheck) load() error {
	apps, err := c.store.Scan()
	if err != nil {
		return err
	}
	c.saved = make([]savedAd, 0, len(apps))
	for _, a := range apps {
		if a.Malformed == nil {
			c.saved = append(c.saved, savedAdOf(a))
		}
	}
	return nil
}

// Find checks the ad first, then the listing as a saved URL, then either
// address as a saved aggregator URL. Within each kind the first folder wins.
func (c *DuplicateCheck) Find(keys map[string]string, jd string) (*Duplicate, error) {
	if c.saved == nil {
		if err := c.load(); err != nil {
			return nil, err
		}
	}
	wanted := adKeyOf(keys[keyCompany], keys[keyRecruiter], keys[keyTitle], jd, keys[keyURL])
	listing := listingKey(keys[keyAggregatorURL])
	var direct, board, linked string
	for i := range c.saved {
		a := &c.saved[i]
		if a.matches(wanted) {
			return &Duplicate{Folder: a.folder}, nil
		}
		if listing != "" && a.key.address == listing && direct == "" {
			direct = a.folder
		}
		if listing != "" && a.listing == listing && board == "" {
			board = a.folder
		}
		if wanted.address != "" && a.listing == wanted.address && linked == "" {
			linked = a.folder
		}
	}
	if folder := cmp.Or(direct, board, linked); folder != "" {
		return &Duplicate{Folder: folder, FromListing: true}, nil
	}
	for _, key := range c.earlier {
		if len(sameAd(wanted, key)) > 0 {
			return &Duplicate{}, nil
		}
	}
	return nil, nil
}

func listingKey(address string) string {
	if u := WebURL(address); u != nil && !isSearchURL(u) {
		return urlKey(u)
	}
	return ""
}

// RememberCandidate includes a reported Sweep candidate in later comparisons.
func (c *DuplicateCheck) RememberCandidate(company, title, jd, address string) {
	c.earlier = append(c.earlier, adKeyOf(company, "", title, jd, address))
}

// RecordImport remembers only accepted rows. A confirmed row is visible to
// the first scan, or inserted in scan order if the check already ran.
func (c *DuplicateCheck) RecordImport(fields CreateFields, folder string) {
	key := adKeyOf(fields.Company, "", fields.Title, "", fields.URL)
	if folder == "" {
		c.earlier = append(c.earlier, key)
	} else if c.saved != nil {
		i, _ := slices.BinarySearchFunc(c.saved, folder, func(a savedAd, folder string) int { return cmp.Compare(a.folder, folder) })
		c.saved = slices.Insert(c.saved, i, savedAd{folder: folder, key: key})
	}
}
