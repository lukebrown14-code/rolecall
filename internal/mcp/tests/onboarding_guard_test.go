package mcp_test

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// newOwner is askedWorkspace for an Owner who has a Contact section and nothing else: no
// Profile text and no professional fact.
func newOwner(t *testing.T) ([]mcp.Tool, *store.Store) {
	t.Helper()
	tools, desktop := askedWorkspace(t)
	doc, err := desktop.ReadProfileDocument("master-profile.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.ReplaceProfileDocument("master-profile.md", "# Profile\n\n## Contact\n\nFictional Person\n", doc.Revision()); err != nil {
		t.Fatal(err)
	}
	return tools, desktop
}

func onboardingStatus(t *testing.T, session *sdk.ClientSession) store.Onboarding {
	t.Helper()
	return decode[store.Onboarding](t, callTool(t, session, "profile_onboarding", args{"action": "status"}))
}

// onboards is the arguments of one onboarding step at the revision status gives now.
func onboards(t *testing.T, session *sdk.ClientSession, action, text string) args {
	t.Helper()
	in := args{"action": action, "revision": onboardingStatus(t, session).Revision}
	if action == "import" {
		in["name"], in["original"] = "resume.txt", base64.StdEncoding.EncodeToString([]byte(text))
		return in
	}
	in["confirmed"] = true
	if text != "" {
		in["text"] = text
	}
	return in
}

// The first Profile is made by onboarding, whatever the mode. The fact it records is a
// Profile, so a second import is a Profile change though master-profile.md is still empty.
func TestOnboardingIsGuardedOnceItHasRecordedAFact(t *testing.T) {
	t.Parallel()
	tools, desktop := newOwner(t)
	setModes(t, desktop, store.GuardrailBlock, store.GuardrailProfile)
	o := says("accept")
	session := connectAs(t, tools, protocols["asked in the result"], &sdk.ClientOptions{ElicitationHandler: o.elicit})
	callOK(t, session, "profile_onboarding", onboards(t, session, "import", "Outcome: Built a fictional bridge"))
	callOK(t, session, "profile_onboarding", onboards(t, session, "confirm", "Outcome: Built a fictional bridge"))
	if onboardingStatus(t, session).HasProfile {
		t.Error("has_profile is true with no text in master-profile.md")
	}
	for _, action := range []string{"import", "answer", "skip"} {
		blockedBy(t, session, desktop.Root(), "profile_onboarding", onboards(t, session, action, "More"), store.GuardrailProfile)
	}
	if asked := o.questions(); len(asked) != 0 {
		t.Errorf("asked %q", asked)
	}
}

// A fact the Owner retired was still recorded, so setup is not open again.
func TestRetiringTheOnlyFactDoesNotReopenOnboarding(t *testing.T) {
	t.Parallel()
	tools, desktop := newOwner(t)
	session := connectAs(t, tools, protocols["asked in the result"], nil)
	callOK(t, session, "profile_onboarding", onboards(t, session, "answer", "Engineer at Fern"))
	facts, err := desktop.CurrentEvidence()
	if err != nil || len(facts) != 1 {
		t.Fatalf("facts = %+v, %v", facts, err)
	}
	if err := desktop.ChangeProfileRecord(store.ProfileChange{Action: "remove", Kind: "evidence", Was: facts[0].ID}); err != nil {
		t.Fatal(err)
	}
	refusedFor(t, session, desktop.Root(), "profile_onboarding", onboards(t, session, "import", "x"), "cannot_ask")
}

// The session that began the first setup finishes its interview at Ask each time without a
// prompt. Importing is a change of its own, and Block stops the interview too.
func TestTheFirstInterviewIsNotCutOff(t *testing.T) {
	t.Parallel()
	for how, protocol := range protocols {
		for client, canAsk := range map[string]bool{"can ask": true, "cannot ask": false} {
			t.Run(how+"/"+client, func(t *testing.T) {
				t.Parallel()
				tools, desktop := newOwner(t)
				o := says("decline")
				outcome, options := "cannot_ask", (*sdk.ClientOptions)(nil)
				if canAsk {
					outcome, options = "declined", &sdk.ClientOptions{ElicitationHandler: o.elicit}
				}
				session := connectAs(t, tools, protocol, options)
				callOK(t, session, "profile_onboarding", onboards(t, session, "answer", "Engineer at Fern"))
				callOK(t, session, "profile_onboarding", onboards(t, session, "skip", ""))
				callOK(t, session, "profile_onboarding", onboards(t, session, "answer", "Cut fictional costs"))
				if asked := o.questions(); len(asked) != 0 {
					t.Fatalf("asked %q during the first interview", asked)
				}
				refusedFor(t, session, desktop.Root(), "profile_onboarding", onboards(t, session, "import", "x"), outcome)

				another := connectAs(t, tools, protocol, options)
				refusedFor(t, another, desktop.Root(), "profile_onboarding", onboards(t, another, "answer", "Managed the fleet"), outcome)
				refusedFor(t, another, desktop.Root(), "profile_onboarding", onboards(t, another, "skip", ""), outcome)

				setModes(t, desktop, store.GuardrailBlock, store.GuardrailProfile)
				blockedBy(t, session, desktop.Root(), "profile_onboarding", onboards(t, session, "answer", "Managed the fleet"), store.GuardrailProfile)
				setModes(t, desktop, store.GuardrailAsk, store.GuardrailProfile)
				callOK(t, session, "profile_onboarding", onboards(t, session, "answer", "Managed the fleet"))
			})
		}
	}
}

// An onboarding step that was refused, or that only read, begins nothing.
func TestARefusedStepDoesNotBeginTheInterview(t *testing.T) {
	t.Parallel()
	tools, desktop := newOwner(t)
	session, other := connectAs(t, tools, protocols["asked in the result"], nil), connectAs(t, tools, protocols["asked in the result"], nil)
	if result := callTool(t, session, "profile_onboarding", args{"action": "answer", "revision": 99, "confirmed": true, "text": "x"}); !result.IsError {
		t.Fatal("a stale answer went ahead")
	}
	callOK(t, other, "profile_onboarding", onboards(t, other, "answer", "Engineer at Fern"))
	refusedFor(t, session, desktop.Root(), "profile_onboarding", onboards(t, session, "answer", "x"), "cannot_ask")
}

// With text already in the Profile no step is exempt, and approving one makes it.
func TestOnboardingAsksWhenTheProfileHasText(t *testing.T) {
	t.Parallel()
	tools, desktop := askedWorkspace(t)
	o := says("accept")
	session := connectAs(t, tools, protocols["asked in the result"], &sdk.ClientOptions{ElicitationHandler: o.elicit})
	if !onboardingStatus(t, session).HasProfile {
		t.Fatal("the fixture has no Profile")
	}
	callOK(t, session, "profile_onboarding", onboards(t, session, "answer", "Engineer at Fern"))
	callOK(t, session, "profile_onboarding", onboards(t, session, "answer", "Managed the fleet"))
	if asked := o.questions(); len(asked) != 2 || !strings.Contains(asked[0], `"Engineer at Fern"`) {
		t.Errorf("asked %q, want one question for each answer", asked)
	}
	if facts, err := desktop.CurrentEvidence(); err != nil || len(facts) != 2 {
		t.Errorf("facts = %+v, %v", facts, err)
	}
}

// A Resume is converted by another program, which starts only once the Owner approved the
// import, and then once.
func TestAnImportIsConvertedOnlyAfterApproval(t *testing.T) {
	for how, protocol := range protocols {
		for _, c := range []struct {
			file, tool, answer string
			runs               int
		}{
			{"resume.pdf", "pdftotext", "accept", 1},
			{"resume.docx", "pandoc", "accept", 1},
			{"resume.pdf", "pdftotext", "decline", 0},
			{"resume.docx", "pandoc", "decline", 0},
		} {
			t.Run(how+"/"+c.file+"/"+c.answer, func(t *testing.T) {
				programs := testenv.FakeBuildTools(t)
				programs.PDFText("Built roads")
				// Each run logs its arguments, one a line, and each program is given "-" or
				// "-f" once a run.
				ran := func() (runs int) {
					for _, arg := range programs.Args(c.tool) {
						if arg == "-f" || c.tool == "pdftotext" && arg == "-" {
							runs++
						}
					}
					if c.tool == "pdftotext" {
						runs /= 2
					}
					return runs
				}
				tools, _ := askedWorkspace(t)
				before := -1
				o := &owner{answer: func(context.Context, string) (*sdk.ElicitResult, error) {
					before = ran()
					return &sdk.ElicitResult{Action: c.answer}, nil
				}}
				session := connectAs(t, tools, protocol, &sdk.ClientOptions{ElicitationHandler: o.elicit})
				in := onboards(t, session, "import", "Built roads")
				in["name"] = c.file
				result := callTool(t, session, "profile_onboarding", in)
				if result.IsError != (c.answer == "decline") {
					t.Fatalf("import = %+v", result.Content)
				}
				if before != 0 {
					t.Errorf("%s ran %d times before the Owner answered", c.tool, before)
				}
				if got := ran(); got != c.runs {
					t.Errorf("%s ran %d times, want %d", c.tool, got, c.runs)
				}
				if draft := onboardingStatus(t, session).Draft; c.runs == 1 && draft != "Built roads" {
					t.Errorf("draft = %q", draft)
				}
			})
		}
	}
}
