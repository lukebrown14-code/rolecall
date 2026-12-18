package store

import (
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
	// search marks a url that is a page of search results.
	search bool
	who    employer
}

func adKeyOf(company, recruiter, title, jdText, adURL string) adKey {
	return adKey{
		address: URLKey(adURL), title: TitleKey(title), hash: JDHash(jdText),
		search: IsSearchURL(adURL), who: employerOf(company, recruiter),
	}
}

// sameAd is why the saved ad theirs looks like the ad wanted, in adfacts' words, or nil.
// A search page is shared by many roles, so wanted's address is not compared when it is one.
func sameAd(wanted, theirs adKey) []string {
	var why []string
	if !wanted.search && wanted.address != "" && theirs.address == wanted.address {
		why = append(why, "same ad URL")
	}
	if wanted.title != "" && theirs.title == wanted.title && sameEmployer(wanted.who, theirs.who) {
		why = append(why, "same employer and title")
	}
	if wanted.hash != "" && theirs.hash == wanted.hash {
		why = append(why, "same ad text")
	}
	return why
}

// SameImportedAd compares two tracker rows using the same URL and employer/title
// rules as LikelyDuplicates. Tracker rows carry neither a recruiter nor ad text.
func SameImportedAd(a, b CreateFields) bool {
	return len(sameAd(adKeyOf(a.Company, "", a.Title, "", a.URL),
		adKeyOf(b.Company, "", b.Title, "", b.URL))) > 0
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
		theirs := ""
		if wanted.hash != "" {
			theirs = adText(a.Folder)
		}
		if len(sameAd(wanted, adKeyOf(a.Company, a.Recruiter, a.Title, theirs, a.URL))) > 0 {
			out = append(out, a)
		}
	}
	return out, nil
}

// SavedFromListing lists the Applications captured from the listing at address (their
// aggregator_url, compared as ad URLs are): the same ad, though url names the employer's
// own posting. A search page lists many ads, so it matches none.
func (s *Store) SavedFromListing(address string) ([]Application, error) {
	key := URLKey(address)
	if key == "" || IsSearchURL(address) {
		return nil, nil
	}
	apps, err := s.Scan()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(apps, func(a Application) bool { return URLKey(a.AggregatorURL) != key }), nil
}
