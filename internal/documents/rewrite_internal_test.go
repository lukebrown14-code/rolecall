package documents

// The rewrites and the PDF names.

import "testing"

func TestTitlecase(t *testing.T) {
	for raw, want := range map[string]string{
		"software engineer":        "Software Engineer",
		"head of the platform":     "Head of the Platform",
		"UpGuard cyber-security":   "UpGuard Cyber Security",
		"(cyber analyst)":          "(Cyber Analyst)",
		"AWS_engineer":             "AWS Engineer",
		"the role of the engineer": "The Role of the Engineer",
		"-the thing":               "the Thing",
		"  ":                       "",
	} {
		if got := titlecase(raw); got != want {
			t.Errorf("titlecase(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestCompanyTitlecaseKeepsHyphens(t *testing.T) {
	for raw, want := range map[string]string{
		"4-Sight Australia":  "4-Sight Australia",
		"sight-corp pty ltd": "Sight-corp Pty Ltd",
		"Sight-Corp":         "Sight-Corp",
		"acme":               "Acme",
		"4-sight australia":  "4-Sight Australia",
	} {
		if got := companyTitlecase(raw); got != want {
			t.Errorf("companyTitlecase(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestKeepLineBreaks(t *testing.T) {
	for _, line := range []string{"Kind regards,", "Regards,", "Yours sincerely,", "Many thanks,", "Thank you,", "Dear Sam Lee,"} {
		text := "Body.\n\n" + line + "\nAlex Quinn\n"
		if got, want := keepLineBreaks(text), "Body.\n\n"+line+"\\\nAlex Quinn\n"; got != want {
			t.Errorf("keepLineBreaks(%q) = %q, want %q", text, got, want)
		}
	}
	bold := "**Languages:** Python, Go\n**Cloud:** AWS\n**Data:** SQL\n\nNext paragraph\n"
	if got, want := keepLineBreaks(bold), "**Languages:** Python, Go\\\n**Cloud:** AWS\\\n**Data:** SQL\n\nNext paragraph\n"; got != want {
		t.Errorf("bold lines = %q, want %q", got, want)
	}
	for _, text := range []string{
		"Kind regards,\n\nAlex Quinn\n",
		"Thanks, Sam, for the call\nand the notes\n",
		"- Built services,\n  and **owned** them\n",
		"```\n**a**\n**b**\n```\n",
		"Kind regards,\\\nAlex Quinn\n",
	} {
		if got := keepLineBreaks(text); got != text {
			t.Errorf("keepLineBreaks(%q) = %q, want it unchanged", text, got)
		}
	}
}

func TestTypstRewrites(t *testing.T) {
	if got, want := stripFirstHeading("\n= Alex Quinn\n\n== Summary\n"), "== Summary\n"; got != want {
		t.Errorf("stripFirstHeading = %q, want %q", got, want)
	}
	markdown := "## Key Skills\n\nGo, \"C#\"\n"
	body := "== Key Skills\nGo, \"C\\#\"\n\n== Experience\n"
	if got, want := skillsAsChips(body, markdown), "== Key Skills\n#skill-chips((\"Go\", \"\\\"C#\\\"\",))\n\n== Experience\n"; got != want {
		t.Errorf("skillsAsChips = %q, want %q", got, want)
	}
	for body, want := range map[string][2]string{
		"Acme — Developer\n\nDear Acme,\n": {"Acme — Developer", "Dear Acme,\n"},
		"Dear Acme,\n\nHello.\n":           {"", "Dear Acme,\n\nHello.\n"},
		"One paragraph only":               {"", "One paragraph only"},
	} {
		if subject, rest := liftSubject(body); subject != want[0] || rest != want[1] {
			t.Errorf("liftSubject(%q) = %q, %q", body, subject, rest)
		}
	}
}
