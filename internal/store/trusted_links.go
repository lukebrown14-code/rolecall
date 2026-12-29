package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// trustedLinksKey is the preference that holds the Profile links the Owner trusts: the only
// ones a Document build fetches (ADR-0022). It is the Owner's alone. No MCP tool writes it,
// and a settings tool's allow-list must never include it.
const trustedLinksKey = "trusted_links"

// ErrTrustNotOwner refuses a change to the trusted links from anyone but the Owner.
var ErrTrustNotOwner = errors.New("only the Owner can trust a link, in Rolecall")

// TrustedLinks are the Profile links the Owner trusts, as Document builds key them, and set
// reports whether they have trusted any yet. Until they have, ProfileLinkSeed's text stands
// in for the list.
func (s *Store) TrustedLinks() (links []string, set bool, err error) {
	w, err := s.readWorkspace()
	if err != nil {
		return nil, false, err
	}
	raw, ok := w.Values[trustedLinksKey]
	if !ok {
		return nil, false, nil
	}
	if err := json.Unmarshal(raw, &links); err != nil {
		return nil, true, err
	}
	return links, true, nil
}

// TrustLinks adds links to the Owner's trusted links. When the Owner has trusted none yet,
// the list starts from seed, the links ProfileLinkSeed's text holds, so trusting one link
// keeps every link they already had. Only the Owner's Store may call it: a Store from
// AsHarness or KeepingPrevious, which clients write through, is refused.
func (s *Store) TrustLinks(seed []string, links ...string) error {
	if s.versionActor() != actorOwner {
		return ErrTrustNotOwner
	}
	return s.exclusively(func(tx *Store) error {
		current, set, err := tx.TrustedLinks()
		if err != nil {
			return err
		}
		if !set {
			current = seed
		}
		next := slices.Clone(current)
		for _, link := range links {
			if link = strings.TrimSpace(link); link != "" {
				next = append(next, link)
			}
		}
		slices.Sort(next)
		next = slices.Compact(next)
		if set && slices.Equal(next, current) {
			return nil
		}
		value, err := json.Marshal(next)
		if err != nil {
			return err
		}
		return tx.changeSetting(trustedLinksKey, value)
	})
}
