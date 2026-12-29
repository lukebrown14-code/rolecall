package mcp_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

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

func unsavedLine(link string) string {
	return "WARNING: " + link + " not checked: the Owner did not add it to the Profile; to trust it, remove it in Rolecall and save, then add it back and save."
}

// linkWorkspace is a build session whose imported projects.md holds ownerLink, whose Lead's
// Resume names every link of these tests, and the Owner's own Store on the same Workspace,
// as the Desktop app opens it.
func linkWorkspace(t *testing.T) (*sdk.ClientSession, *store.Store) {
	t.Helper()
	session, root, _ := buildSessionWith(t, nil, map[string]string{"profile/projects.md": ownerLink + "\n"})
	writeFile(t, filepath.Join(root, "jobs", "SWE", "acme", "resume.md"),
		buildResume+"\n## Links\n\n"+ownerLink+" "+clientLink+" https://"+clientContact+"\n")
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
	read := readProfile(t, session, "projects.md")
	decode[profileWriteOut](t, callTool(t, session, "replace_profile_file", map[string]any{
		"file": "projects.md", "revision": read.Revision, "text": read.Text + clientLink + "\n",
	}))
	return readProfile(t, session, "projects.md")
}

// A build fetches only the Profile links the Owner saved or imported (ADR-0022). A link a
// client adds through MCP, by any route, waits until the Owner saves a file that holds it.
func TestBuildTrustsOnlyProfileLinksTheOwnerAdded(t *testing.T) {
	t.Run("imported links are trusted", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), "WARNING: "+clientLink+" not checked: not in the Profile.")
	})
	t.Run("a whole file the client replaced on top of an Owner version", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		doc, err := owner.ReadProfileFile("projects.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := owner.WriteProfileFile("projects.md", ownerLink+"\n\nOwner's projects.\n", doc.Revision()); err != nil {
			t.Fatal(err)
		}
		clientAddsLink(t, session)
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), unsavedLine(clientLink))
	})
	t.Run("a section the client replaced", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		read := readProfile(t, session, "master-profile.md")
		decode[profileWriteOut](t, callTool(t, session, "replace_profile_section", map[string]any{
			"file": "master-profile.md", "revision": read.Revision, "section": sectionIndex(t, read, "Key Skills keyword pool"),
			"heading": "Key Skills keyword pool", "body": "Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux\n\nSee " + clientLink + "\n",
		}))
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), unsavedLine(clientLink))
	})
	t.Run("a Contact link the client added", func(t *testing.T) {
		session, _ := linkWorkspace(t)
		read := readProfile(t, session, "master-profile.md")
		body := sectionBody(t, read.Text, "Contact")
		body = strings.Replace(body, "| Email | alex.quinn@example.test |\n", "| Email | alex.quinn@example.test |\n| LinkedIn | "+clientContact+" |\n", 1)
		decode[profileWriteOut](t, callTool(t, session, "replace_profile_section", map[string]any{
			"file": "master-profile.md", "revision": read.Revision, "section": sectionIndex(t, read, "Contact"), "heading": "Contact", "body": body,
		}))
		wantLines(t, gateLines(t, session), unsavedLine("https://"+clientContact))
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
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), unsavedLine(clientLink))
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
	t.Run("an Owner save that keeps it does not trust it", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		with := clientAddsLink(t, session)
		if _, err := owner.WriteProfileFile("projects.md", with.Text+"\nChecked by the Owner.\n", with.Revision); err != nil {
			t.Fatal(err)
		}
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), unsavedLine(clientLink))
	})
	t.Run("an Owner save of another section does not trust it", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		read := readProfile(t, session, "master-profile.md")
		decode[profileWriteOut](t, callTool(t, session, "replace_profile_section", map[string]any{
			"file": "master-profile.md", "revision": read.Revision, "section": sectionIndex(t, read, "Key Skills keyword pool"),
			"heading": "Key Skills keyword pool", "body": "Python, Docker, SQL, Git, REST, CI/CD, Testing, Linux\n\nSee " + clientLink + "\n",
		}))
		read = readProfile(t, session, "master-profile.md")
		if _, _, err := owner.SetProfileSection(sectionIndex(t, read, "Headlines"), "| Track | Headline |\n| :-- | :-- |\n| SWE | Full Stack Software Engineer |\n| General | Engineer |\n", read.Revision); err != nil {
			t.Fatal(err)
		}
		wantLines(t, gateLines(t, session), unsavedLine(clientLink))
	})
	t.Run("the Owner removing it, saving, adding it back and saving trusts it", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		with := clientAddsLink(t, session)
		without := ownerSaves(t, owner, ownerLink+"\n", with.Revision)
		ownerSaves(t, owner, with.Text, without.Revision())
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), trustedLine(clientLink))
	})
	t.Run("an undo of the Owner removing it does not trust it", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		with := clientAddsLink(t, session)
		if err := owner.PutProfileFileBack("projects.md", ownerSaves(t, owner, ownerLink+"\n", with.Revision)); err != nil {
			t.Fatal(err)
		}
		if got := readProfile(t, session, "projects.md"); got.Text != with.Text {
			t.Fatalf("undone projects.md = %q, want %q", got.Text, with.Text)
		}
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), unsavedLine(clientLink))
	})
	t.Run("a client re-adding it after the Owner removed it", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		with := clientAddsLink(t, session)
		ownerSaves(t, owner, ownerLink+"\n", with.Revision)
		clientAddsLink(t, session)
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), unsavedLine(clientLink))
	})
	t.Run("an Owner restore of a version holding it does not trust it", func(t *testing.T) {
		session, owner := linkWorkspace(t)
		with := clientAddsLink(t, session)
		ownerSaves(t, owner, ownerLink+"\n", with.Revision)
		history := decode[profileHistoryOut](t, callTool(t, session, "profile_history", map[string]any{"file": "projects.md"}))
		if err := owner.ChangeProfileRecord(store.ProfileChange{Action: "restore", Kind: "document", Was: history.Versions[0].Version, Restore: history.Versions[1].Version}); err != nil {
			t.Fatal(err)
		}
		if got := readProfile(t, session, "projects.md"); got.Text != with.Text {
			t.Fatalf("restored projects.md = %q, want %q", got.Text, with.Text)
		}
		wantLines(t, gateLines(t, session), trustedLine(ownerLink), unsavedLine(clientLink))
	})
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
