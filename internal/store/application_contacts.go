package store

import (
	"fmt"
	"slices"
	"strings"
)

// Contact is a person at the employer or the recruiter: a Name, a Role, and an Email or
// a URL (a LinkedIn page). Not the Owner's own Contact, which is part of the Profile.
type Contact struct{ Name, Role, Email, URL string }

// Reach is how to get hold of the Contact: the email, else the URL.
func (c Contact) Reach() string {
	if c.Email != "" {
		return c.Email
	}
	return c.URL
}

// Label is the Contact on one line: "Sam Lee, Recruiter · sam@example.test".
func (c Contact) Label() string {
	s := c.Name
	if c.Role != "" {
		if s != "" {
			s += ", "
		}
		s += c.Role
	}
	if r := c.Reach(); r != "" {
		if s != "" {
			s += " · "
		}
		s += r
	}
	return s
}

// Empty reports a Contact with no name, email or URL: nobody to write to.
func (c Contact) Empty() bool { return c.Name == "" && c.Email == "" && c.URL == "" }

// readContactEntry reads one "  - {name: …}" line of contacts.
func readContactEntry(line string) (Contact, error) {
	body, ok := strings.CutPrefix(line, "  - ")
	if !ok {
		return Contact{}, fmt.Errorf("invalid contacts entry or unexpected nesting")
	}
	m, _, err := parseFlow(body)
	if err != nil {
		return Contact{}, err
	}
	c := Contact{Name: DisplayText(m["name"]), Role: DisplayText(m["role"]), Email: DisplayText(m["email"]), URL: DisplayText(m["url"])}
	if c.Empty() {
		return Contact{}, errEmptyContact
	}
	return c, nil
}

// legacyContact reads the dashboard era's `contact: Name` as a Contact: an address with
// an @ is an email, a web address a URL, anything else a name.
func legacyContact(v string) (Contact, bool) {
	v = strings.TrimSpace(DisplayText(v))
	switch {
	case v == "":
		return Contact{}, false
	case strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://"):
		return Contact{URL: v}, true
	case strings.Contains(v, "@") && !strings.ContainsAny(v, " \t"):
		return Contact{Email: v}, true
	}
	return Contact{Name: v}, true
}

// SetContacts replaces the contacts list; an empty list removes it.
func (s *Store) SetContacts(folder string, contacts []Contact) error {
	for _, c := range contacts {
		if c.Empty() {
			return fmt.Errorf("a contact needs a name, an email or a URL")
		}
	}
	return s.update(folder, func(r *applicationColumnsRow, _ Application) error {
		r.contacts = slices.Clone(contacts)
		return nil
	})
}
