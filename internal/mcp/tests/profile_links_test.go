package mcp_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	rolecalldocs "github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The links of these tests are on this machine, so a build that trusts one says so without
// fetching it, and one it does not trust says why.
const (
	ownerLink  = "http://127.0.0.1:9/owner"
	clientLink = "http://127.0.0.1:9/client"
	// clientContact is a LinkedIn the Contact names without a scheme, printed as https.
	clientContact = "127.0.0.1:9/in/client"
)

func trustedLine(link string) string {
	return "WARNING: " + link + " could not be verified (local network address, not fetched)."
}

func untrustedLine(link string) string {
	return "WARNING: " + link + " not checked: the Owner has not trusted it; they can trust it in Rolecall, Profile → Links to check."
}

// linkWorkspace is a build session whose imported projects.md holds ownerLink, whose Lead's
// Resume names every link of these tests and more, and the Owner's own Store on the same
// Workspace, as the Desktop app opens it.
func linkWorkspace(t *testing.T, more ...string) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	session, root, _ := buildSessionWith(t, nil, map[string]string{"profile/projects.md": ownerLink + "\n"})
	writeFile(t, filepath.Join(root, "jobs", "SWE", "acme", "resume.md"),
		buildResume+"\n## Links\n\n"+strings.Join(append([]string{ownerLink, clientLink, "https://" + clientContact}, more...), " ")+"\n")
	owner, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	return session, owner
}

// gateLines builds the Lead and returns its gate results.
func gateLines(t *testing.T, session *sdk.ClientSession) []string {
	t.Helper()
	return decode[built](t, callTool(t, session, "build_documents", map[string]any{"id": "SWE/acme"})).GateResults
}

func wantLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("gate_results = %q\nwant %q", got, line)
		}
	}
}

// clientAddsLink has the client add clientLink to projects.md, on top of what is there.
func clientAddsLink(t *testing.T, session *sdk.ClientSession) profileFileOut {
	t.Helper()
	return clientAppends(t, session, "projects.md", clientLink)
}

// clientAppends has the client add a line to the end of file.
func clientAppends(t *testing.T, session *sdk.ClientSession, file, line string) profileFileOut {
	t.Helper()
	read := readProfile(t, session, file)
	decode[profileWriteOut](t, callTool(t, session, "replace_profile_file", map[string]any{
		"file": file, "revision": read.Revision, "text": read.Text + line + "\n",
	}))
	return readProfile(t, session, file)
}

// clientWritesSection has the client replace the Key Skills section with one holding text.
func clientWritesSection(t *testing.T, session *sdk.ClientSession, text string) {
	t.Helper()
	read := readProfile(t, session, "master-profile.md")
	decode[profileWriteOut](t, callTool(t, session, "replace_profile_section", map[string]any{
		"file": "master-profile.md", "revision": read.Revision, "section": sectionIndex(t, read, "Key Skills keyword pool"),
		"heading": "Key Skills keyword pool", "body": "Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux\n\nSee " + text + "\n",
	}))
}

// clientWritesContact has the client add a Contact row.
func clientWritesContact(t *testing.T, session *sdk.ClientSession, field, value string) {
	t.Helper()
	read := readProfile(t, session, "master-profile.md")
	body := sectionBody(t, read.Text, "Contact") + "| " + field + " | " + value + " |\n"
	decode[profileWriteOut](t, callTool(t, session, "replace_profile_section", map[string]any{
		"file": "master-profile.md", "revision": read.Revision, "section": sectionIndex(t, read, "Contact"), "heading": "Contact", "body": body,
	}))
}

// ownerSaves saves projects.md as the Owner does in Desktop.
func ownerSaves(t *testing.T, owner *store.Store, text, was string) store.ProfileFileEdit {
	t.Helper()
	edit, err := owner.WriteProfileFile("projects.md", text, was)
	if err != nil {
		t.Fatal(err)
	}
	return edit
}

// A build fetches only the Profile links the Owner trusts (ADR-0022): the links they had
// before any client edit, and the ones they trust in Desktop. A link a client adds, by any
// route, waits for Trust this link.
func TestBuildTrustsOnlyProfileLinksTheOwnerTrusts(t *testing.T) {
	t.Run("imported links are trusted", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), "WARNING: "+clientLink+" not checked: not in the Profile.")
	})
	t.Run("a whole file the client replaced", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		clientAddsLink(t, session)
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), untrustedLine(clientLink))
	})
	t.Run("a section the client replaced", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		clientWritesSection(t, session, clientLink)
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), untrustedLine(clientLink))
	})
	t.Run("a Contact link the client added", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		clientWritesContact(t, session, "LinkedIn", clientContact)
		wantLines(t, gateLines(t, session), untrustedLine("https://"+clientContact))
	})
	t.Run("a client version the client restored", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		with := clientAddsLink(t, session)
		decode[profileWriteOut](t, callTool(t, session, "replace_profile_file", map[string]any{
			"file": "projects.md", "revision": with.Revision, "text": ownerLink + "\n",
		}))
		history := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "projects.md"}))
		decode[profileChangeOut](t, callTool(t, session, "restore_profile_version", map[string]any{
			"file": "projects.md", "was": history.Versions[0].Version, "version": history.Versions[1].Version,
		}))
		if got := readProfile(t, session, "projects.md"); !strings.Contains(got.Text, clientLink) {
			t.Fatalf("restored projects.md = %q, want the client's version", got.Text)
		}
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), untrustedLine(clientLink))
	})
	t.Run("an onboarding answer", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		status := decode[store.Onboarding](t, callTool(t, session, "profile_onboarding", map[string]any{"action": "status"}))
		if status.Question == "" {
			t.Fatalf("onboarding status = %+v, want a question", status)
		}
		decode[store.Onboarding](t, callTool(t, session, "profile_onboarding", map[string]any{
			"action": "answer", "revision": status.Revision, "confirmed": true, "text": "Portfolio: " + clientLink,
		}))
		wantLines(t, gateLines(t, session), "WARNING: "+clientLink+" not checked: not in the Profile.")
	})
	t.Run("the Owner trusts it in Desktop", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		clientAddsLink(t, session)
		if err := rolecalldocs.TrustProfileLink(owner, clientLink); err != nil {
			t.Fatal(err)
		}
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), trustedLine(clientLink))
	})
	t.Run("a client's Store cannot trust it", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		clientAddsLink(t, session)
		if err := rolecalldocs.TrustProfileLink(owner.AsHarness(), clientLink); !errors.Is(err, store.ErrTrustNotOwner) {
			t.Fatalf("TrustProfileLink through the client's Store = %v, want ErrTrustNotOwner", err)
		}
		wantLines(t, gateLines(t, session), untrustedLine(clientLink))
	})
	t.Run("an address the Profile does not hold cannot be trusted", func(t *testing.T) {
		_, owner := linkWorkspace(t)
		if err := rolecalldocs.TrustProfileLink(owner, clientLink); !errors.Is(err, rolecalldocs.ErrNotProfileLink) {
			t.Fatalf("TrustProfileLink = %v, want ErrNotProfileLink", err)
		}
	})
}

// No Owner save, undo or restore trusts a link a client added, in any form a Desktop writer
// may clean up: only Trust this link does.
func TestNoOwnerWriteTrustsAClientLink(t *testing.T) {
	const (
		marked   = "https://127.0.0.1:9/li"
		noted    = "http://127.0.0.1:9/note"
		hidden   = "http://127.0.0.1:9/zw"
		tagged   = "http://127.0.0.1:9/tag"
		inMarker = "http://127.0.0.1:9/comment"
	)
	for _, tc := range []struct {
		name, link string
		steps      func(t *testing.T, session *sdk.ClientSession, owner *store.Store)
	}{
		{"an Owner save that keeps it", clientLink, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			with := clientAddsLink(t, session)
			ownerSaves(t, owner, with.Text+"\nChecked by the Owner.\n", with.Revision)
		}},
		{"a save from the projects.md editor", clientLink, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			clientAddsLink(t, session)
			ownerEditsProjects(t, owner)
		}},
		{"an Owner save of another section", clientLink, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			clientWritesSection(t, session, clientLink)
			ownerFixesTypo(t, owner, "Headlines")
		}},
		{"the Owner removing it, saving, adding it back and saving", clientLink, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			with := clientAddsLink(t, session)
			without := ownerSaves(t, owner, ownerLink+"\n", with.Revision)
			ownerSaves(t, owner, with.Text, without.Revision())
		}},
		{"an undo of the Owner removing it", clientLink, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			with := clientAddsLink(t, session)
			if err := owner.PutProfileFileBack("projects.md", ownerSaves(t, owner, ownerLink+"\n", with.Revision)); err != nil {
				t.Fatal(err)
			}
		}},
		{"a client re-adding it after the Owner removed it", clientLink, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			with := clientAddsLink(t, session)
			ownerSaves(t, owner, ownerLink+"\n", with.Revision)
			clientAddsLink(t, session)
		}},
		{"an Owner restore of a version holding it", clientLink, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			with := clientAddsLink(t, session)
			ownerSaves(t, owner, ownerLink+"\n", with.Revision)
			history := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "projects.md"}))
			if err := owner.ChangeProfileRecord(store.ProfileChange{Action: "restore", Kind: "document", Was: history.Versions[0].Version, Restore: history.Versions[1].Version}); err != nil {
				t.Fatal(err)
			}
		}},
		{"B1: a marked-up LinkedIn, then a Phone change", marked, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			clientWritesContact(t, session, "LinkedIn", "ht**tp**s://127.0.0.1:9/li")
			ownerEditsPhone(t, owner)
		}},
		{"B1: a GitHub with a note, then a Phone change", noted, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			clientWritesContact(t, session, "GitHub", noted+"*(n)*")
			ownerEditsPhone(t, owner)
		}},
		{"B2: a zero-width space, then a typo fix", hidden, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			clientWritesSection(t, session, "ht\u200btp://127.0.0.1:9/zw")
			ownerFixesTypo(t, owner, "Key Skills keyword pool")
		}},
		{"tag characters, then a typo fix", tagged, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			clientWritesSection(t, session, "ht\U000E0041tp://127.0.0.1:9/tag")
			ownerFixesTypo(t, owner, "Key Skills keyword pool")
		}},
		{"a zero-width space inside a comment marker, then a typo fix", inMarker, func(t *testing.T, session *sdk.ClientSession, owner *store.Store) {
			clientWritesSection(t, session, "ht<\u200b!-- x -->tp://127.0.0.1:9/comment")
			ownerFixesTypo(t, owner, "Key Skills keyword pool")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, owner := linkWorkspace(t, tc.link)
			tc.steps(t, session, owner)
			if got := gateLines(t, session); slices.Contains(got, trustedLine(tc.link)) {
				t.Fatalf("an Owner write trusted %s: %q", tc.link, got)
			}
		})
	}
}

// The links the Owner had are trusted without a click: each one in a version the Owner saved
// or imported before the file's first client edit. Once the Owner trusts a link, the list is
// theirs alone, and a save grants nothing even in a file no client wrote.
func TestTrustedLinksSeed(t *testing.T) {
	const before, after = "http://127.0.0.1:9/before", "http://127.0.0.1:9/after"
	t.Run("an Owner link from before the file's first client edit", func(t *testing.T) {
		session, owner := linkWorkspace(t, before, after)
		ownerAppends(t, owner, before)
		clientWritesContact(t, session, "Location", "Sydney")
		ownerAppends(t, owner, after)
		wantLines(t, gateLines(t, session), trustedLine(before), untrustedLine(after))
	})
	t.Run("after the Owner trusts a link", func(t *testing.T) {
		session, owner := linkWorkspace(t, after)
		clientAddsLink(t, session)
		if err := rolecalldocs.TrustProfileLink(owner, clientLink); err != nil {
			t.Fatal(err)
		}
		ownerAppends(t, owner, after)
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), trustedLine(clientLink), untrustedLine(after))
	})
}

// ownerAppends adds a line to the Key Skills section of master-profile.md, as the Owner does
// in Desktop.
func ownerAppends(t *testing.T, owner *store.Store, line string) {
	t.Helper()
	doc, err := owner.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	sections := store.ProfileSectionsOf(string(doc.Bytes()))
	i := slices.IndexFunc(sections, func(s store.ProfileSection) bool { return s.Heading == "Key Skills keyword pool" })
	if _, _, err := owner.SetProfileSection(i, sections[i].Body+"\n\n"+line+"\n", doc.Revision()); err != nil {
		t.Fatal(err)
	}
}

// ownerEditsPhone changes only the Phone in the Desktop Contact form, which sends back every
// field as the form showed it and rewrites every row.
func ownerEditsPhone(t *testing.T, owner *store.Store) {
	t.Helper()
	doc, err := owner.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := store.ContactFields(string(doc.Bytes()))
	fields["Phone"] = "+61 400 000 000"
	if _, _, err := owner.SetProfileContact(fields, doc.Revision()); err != nil {
		t.Fatal(err)
	}
}

// ownerEditsProjects saves projects.md from the Desktop editor: the text it shows, with a line
// added and every line break as a browser sends it.
func ownerEditsProjects(t *testing.T, owner *store.Store) {
	t.Helper()
	doc, err := owner.ReadProfileFile("projects.md")
	if err != nil {
		t.Fatal(err)
	}
	text, err := doc.Text()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.WriteProfileFile("projects.md", strings.ReplaceAll(text+"Typo fixed.\n", "\n", "\r\n"), doc.Revision()); err != nil {
		t.Fatal(err)
	}
}

// ownerFixesTypo saves a section from the Desktop section editor: what the form shows,
// with a line added.
func ownerFixesTypo(t *testing.T, owner *store.Store, heading string) {
	t.Helper()
	doc, err := owner.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	sections := store.ProfileSectionsOf(string(doc.Bytes()))
	i := slices.IndexFunc(sections, func(s store.ProfileSection) bool { return s.Heading == heading })
	if i < 0 {
		t.Fatalf("no section %q", heading)
	}
	if _, _, err := owner.SetProfileSection(i, sections[i].Body+"\n\nTypo fixed.\n", doc.Revision()); err != nil {
		t.Fatal(err)
	}
}
