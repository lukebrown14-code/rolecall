package documents

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// trustedLinks are the keys of the Profile links a build may fetch (ADR-0022): the Owner's
// trusted links, or, until they have trusted one, the links of the Profile text no client
// wrote (store.ProfileLinkSeed). versioned is false for a Workspace with no Profile history,
// whose every link is the Owner's.
func trustedLinks(st *store.Store) (trusted map[string]bool, versioned bool, err error) {
	links, set, err := st.TrustedLinks()
	if err != nil {
		return nil, true, err
	}
	if set {
		trusted = map[string]bool{}
		for _, link := range links {
			trusted[link] = true
		}
		return trusted, st.HasProfileHistory(), nil
	}
	return seedLinks(st)
}

// seedLinks are the keys of the links the text of store.ProfileLinkSeed holds.
func seedLinks(st *store.Store) (map[string]bool, bool, error) {
	texts, versioned, err := st.ProfileLinkSeed()
	if err != nil || !versioned {
		return nil, versioned, err
	}
	seed := map[string]bool{}
	for _, t := range texts {
		master, projects := t.Text, ""
		if t.File == "projects.md" {
			master, projects = "", t.Text
		}
		for key := range linksOf(master, projects) {
			seed[key] = true
		}
	}
	return seed, true, nil
}

// ProfileLink is a link of the Profile the Owner has not trusted, which no build fetches.
type ProfileLink struct {
	// Address is what a build would fetch, as the trusted links key it.
	Address string
	// Shown is Address with every character outside printable ASCII written as its code
	// point, such as [U+200B], so a hidden or lookalike character is plain to see; it is
	// Address when there is none.
	Shown string
}

// UntrustedProfileLinks are the links master-profile.md and projects.md hold that the Owner
// has not trusted, for the Desktop app to offer "Trust this link". A Workspace with no
// Profile history trusts every link and has none.
func UntrustedProfileLinks(st *store.Store) ([]ProfileLink, error) {
	trusted, versioned, err := trustedLinks(st)
	if err != nil || !versioned {
		return nil, err
	}
	current, err := currentLinks(st)
	if err != nil {
		return nil, err
	}
	var out []ProfileLink
	for _, key := range current {
		if !trusted[key] {
			out = append(out, ProfileLink{Address: key, Shown: shownAddress(key)})
		}
	}
	return out, nil
}

// TrustProfileLink adds address, one of UntrustedProfileLinks, to the Owner's trusted links.
// The first time, the list starts from the links the Owner already had (seedLinks), so they
// stay trusted. st must be the Owner's Store: the store refuses a client's.
func TrustProfileLink(st *store.Store, address string) error {
	untrusted, err := UntrustedProfileLinks(st)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(untrusted, func(l ProfileLink) bool { return l.Address == address }) {
		return ErrNotProfileLink
	}
	seed, _, err := seedLinks(st)
	if err != nil {
		return err
	}
	return st.TrustLinks(sortedKeys(seed), address)
}

// ErrNotProfileLink refuses to trust an address the Profile does not hold, or one already
// trusted.
var ErrNotProfileLink = errors.New("that link is not an untrusted link of the Profile")

// currentLinks are the keys of the links master-profile.md and projects.md hold now, sorted.
func currentLinks(st *store.Store) ([]string, error) {
	var texts [2]string
	for i, name := range []string{"master-profile.md", "projects.md"} {
		doc, err := st.ReadProfileDocument(name)
		if err != nil {
			return nil, err
		}
		texts[i] = string(doc.Bytes())
	}
	return sortedKeys(linksOf(texts[0], texts[1])), nil
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// shownAddress is address with each character outside printable ASCII as [U+XXXX], whether
// written as itself or percent-encoded as linkKey writes it: "cl%D1%96ent" is "cl[U+0456]ent".
func shownAddress(address string) string {
	var b strings.Builder
	for i := 0; i < len(address); {
		if encoded, n := encodedRunes(address[i:]); n > 0 {
			for _, r := range encoded {
				fmt.Fprintf(&b, "[U+%04X]", r)
			}
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(address[i:])
		if r > ' ' && r < unicode.MaxASCII {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, "[U+%04X]", r)
		}
		i += size
	}
	return b.String()
}

// encodedRunes reads the percent-encoded bytes at the start of s that are not ASCII, as
// UTF-8: the runes and how many bytes of s they took, or 0 when there are none or they are
// not valid UTF-8.
func encodedRunes(s string) (string, int) {
	var raw []byte
	n := 0
	for n+3 <= len(s) && s[n] == '%' {
		v, err := strconv.ParseUint(s[n+1:n+3], 16, 8)
		if err != nil || v < 0x80 {
			break
		}
		raw = append(raw, byte(v))
		n += 3
	}
	if n == 0 || !utf8.Valid(raw) {
		return "", 0
	}
	return string(raw), n
}
