package documents

import (
	"github.com/lukebrown14-code/rolecall/internal/store"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

// slowDropAddresses is dropAddresses as it was first written: it reads each run again from
// every character, which is the plain meaning of the pattern and far too slow.
func slowDropAddresses(text string) string {
	local := func(r rune) bool { return isWord(r) || r == '.' || r == '+' || r == '-' }
	domain := func(r rune) bool { return isWord(r) || r == '.' || r == '-' }
	end := func(i int) int {
		for _, scheme := range []string{"http://", "https://"} {
			if rest := i + len(scheme); strings.HasPrefix(text[i:], scheme) && runEnd(text, rest, notSpace) > rest {
				return runEnd(text, rest, notSpace)
			}
		}
		if !atBoundary(text, i) {
			return -1
		}
		if at := runEnd(text, i, local); at > i && strings.HasPrefix(text[at:], "@") {
			for stop := runEnd(text, at+1, domain); stop > at+1; stop-- {
				if atBoundary(text, stop) {
					return stop
				}
			}
		}
		for dot := runEnd(text, i, notSpace) - 1; dot > i; dot-- {
			for _, tld := range []string{".dev", ".com", ".io", ".au"} {
				if strings.HasPrefix(text[dot:], tld) && atBoundary(text, dot+len(tld)) {
					return dot + len(tld)
				}
			}
		}
		return -1
	}
	var b strings.Builder
	for i := 0; i < len(text); {
		if stop := end(i); stop >= 0 {
			b.WriteByte(' ')
			i = stop
			continue
		}
		n := runeLen(text, i)
		b.WriteString(text[i : i+n])
		i += n
	}
	return b.String()
}

// Which numbers the fact gate sees must not change with how fast it finds them.
func TestDropAddressesKeepsItsMeaning(t *testing.T) {
	t.Parallel()
	pieces := []string{"a", "7", ".", "@", "+", "-", "_", "/", ",", " ", "\n", "é", "日", "\xff", "\x1c", ".com", ".au", ".io", ".dev", "http://", "https://", "x.y@", "99%"}
	random := rand.New(rand.NewPCG(1, 2))
	for range 200_000 {
		var b strings.Builder
		for range 1 + random.IntN(12) {
			b.WriteString(pieces[random.IntN(len(pieces))])
		}
		text := b.String()
		if got, want := dropAddresses(text), slowDropAddresses(text); got != want {
			t.Fatalf("dropAddresses(%q) = %q, want %q", text, got, want)
		}
	}
}

// One long unbroken run. Read again from each character, any of these takes many minutes;
// read once, well under a second. The limit is only there to end the test.
func TestTheFactGateReadsALongRunOnce(t *testing.T) {
	t.Parallel()
	const size, limit = 1 << 18, time.Minute
	gates := Gates{Profile: Profile{Master: "## Facts that are NOT available\n\n- No Kubernetes experience\n"}}
	long := func(piece string) string { return strings.Repeat(piece, size/len(piece)) }
	for _, tc := range []struct {
		name, text string
		letter     bool
		// want is the end of the run, which is found only if the gate read all of it.
		want string
	}{
		{"dots", long("a.") + " 98765", false, "number '98765'"},
		{"words with no space", long("a-") + "/98765", false, "number '98765'"},
		{"mail signs", long("a@") + " 98765", false, "number '98765'"},
		{"domains", long("a.com/") + " 98765", false, "number '98765'"},
		{"no domain in many words", long("a ") + " 98765", false, "number '98765'"},
		{"nearly a placeholder", "a" + long("X") + " TODO", false, "placeholder left in the text: 'TODO'"},
		{"placeholders that do not end", long("-XXXa") + " TODO", false, "placeholder left in the text: 'TODO'"},
		{"a disclaimed term", "no " + strings.Repeat(long("kubernetes,"), 4) + ". Kubernetes", true, "'Kubernetes' is on the profile's"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			done := make(chan []string, 1)
			go func() { done <- gates.FactErrors(tc.text, tc.letter, "") }()
			select {
			case errs := <-done:
				if !strings.Contains(strings.Join(errs, "\n"), tc.want) {
					t.Errorf("the gate missed what follows the run: want %q in %d errors", tc.want, len(errs))
				}
			case <-time.After(limit):
				t.Fatal("the fact gate is still reading")
			}
		})
	}
}

// A number inside a long unbroken run is checked like any other.
func TestANumberInALongRunIsChecked(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("a/", 40_000) + "98765/" + strings.Repeat("b/", 40_000)
	errs := Gates{}.FactErrors(text, false, "")
	if len(errs) != 1 || !strings.Contains(errs[0], "number '98765'") {
		t.Errorf("errors = %d, want the one number", len(errs))
	}
}

// A marker inside a word is the word's own letters.
func TestAMarkerInsideAWordIsNoPlaceholder(t *testing.T) {
	if found := placeholders("aXXXX MTODO XXXXa TBDs"); len(found) != 0 {
		t.Errorf("placeholders = %q, want none", found)
	}
	if found := placeholders("-XXXX, TODO"); len(found) != 2 {
		t.Errorf("placeholders = %q, want both", found)
	}
}

func TestExperienceMetadataAndDateFormats(t *testing.T) {
	g := Gates{}
	g.Profile.Master = "<!-- rolecall:keep-experience a726" + strings.Repeat("b", 60) + " -->\n\n## Experience\n\n### Studio\n**Dates:** 2020-04 – 2022-06\n**Canonical title:** Designer\n\n## Summary\n"
	if len(g.FactErrors("Led a team of 726 people.", false, "")) == 0 {
		t.Fatal("a keep marker approved an unsupported number")
	}
	if errs := g.FactErrors("## Professional Experience\n\n### Designer — Studio | Apr 2020 – Jun 2022\n", false, ""); len(errs) != 0 {
		t.Fatalf("equivalent dates rejected: %v", errs)
	}
}

func TestStarterProfileGuideSuppliesNoApprovedNumbers(t *testing.T) {
	g := Gates{}
	g.Profile.Master = store.ProfileSkeleton(nil)
	for _, claim := range []string{"Led 6 people.", "Led 6+ people."} {
		if len(g.FactErrors(claim, false, "")) == 0 {
			t.Errorf("starter Profile approved %q", claim)
		}
	}
}

func TestExperienceDateMonthSpellings(t *testing.T) {
	if normalDates("April 2020 – Sept 2022") != normalDates("Apr 2020 – Sep 2022") {
		t.Fatal("equivalent month spellings differ")
	}
}
