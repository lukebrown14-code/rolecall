package store

import (
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// AUD-010: a SQLite row maps straight to an Application. These tests hold that mapping to
// the text projection it replaced: for every row, typed load and reading the row's meta.yml
// projection give the same Application, malformed or not, with the same reason. Only a
// refusal of the projection's line layout has no row counterpart (layoutRefusal).

// textProjection is how a row read before AUD-010: its meta.yml projection, parsed.
func textProjection(r *applicationColumnsRow, folder string) Application {
	if r.broken != nil || len(r.history) == 0 {
		return r.application(folder) // never reached the text reader
	}
	a := readApplication(folder, []byte(strings.Join(r.lines(), "\n")+"\n"))
	if parse, ok := a.Malformed.(*ParseError); ok {
		parse.Path, parse.Line = folder, 0
	}
	a.SubmissionState = r.submission
	a.Assessment, a.OwnerInterest = r.assessment, r.ownerInterest
	return a
}

func assertTypedMatchesText(t *testing.T, name string, r *applicationColumnsRow) {
	t.Helper()
	folder := "/ws/jobs/SWE/" + name
	got, want := r.application(folder), textProjection(r, folder)
	if layoutRefusal(want.Malformed) {
		// The text's layout, which a row does not have, failed first: a value broke a
		// line or its brackets. The row is refused all the same, for what the value is.
		if got.Malformed == nil {
			t.Fatalf("%s: typed load accepted a row its text projection refuses (%v)\nrow %#v", name, want.Malformed, r)
		}
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: typed load differs from the text projection\nrow   %#v\ntyped %#v %v\ntext  %#v %v", name, r, got, got.Malformed, want, want.Malformed)
	}
}

// layoutRefusal reports a text reader refusal about the text's lines rather than any value:
// what a CR, a newline, a comma or a bracket in an unquoted history or next_step value
// does to its projection.
func layoutRefusal(err error) bool {
	parse, ok := err.(*ParseError)
	if !ok {
		return false
	}
	reason := parse.Reason.Error()
	return reason == "expected UTF-8, LF and trailing newline" || reason == "invalid status_log entry or unexpected nesting" ||
		strings.HasPrefix(reason, "invalid flow map") // next_step's at is written unquoted
}

// integerColumns and realColumns are the STRICT column types the driver returns as int64
// and float64; every other column is TEXT.
var integerColumns = []string{keyApplicants, "term_months", "resume_only", keyFilterOverruled, keyClosesUnclear}
var realColumns = []string{"pay_min", "pay_max", "salary_expected"}

// rowFromMeta builds the row an import of a meta.yml stores, typed as the driver returns it.
func rowFromMeta(t *testing.T, path string, data []byte) (*applicationColumnsRow, bool) {
	a := readApplication(filepath.Dir(path), data)
	if a.Malformed != nil || len(a.StatusLog) == 0 {
		return nil, false
	}
	args, err := applicationValues(a, strings.Split(string(data), "\n"))
	if err != nil {
		return nil, false
	}
	r := &applicationColumnsRow{values: make([]any, len(applicationColumns)), track: a.Track,
		contacts: slices.Clone(a.Contacts), history: slices.Clone(a.StatusLog)}
	for i, v := range args[:len(applicationColumns)] {
		key := applicationColumns[i]
		switch v := v.(type) {
		case nil:
		case bool:
			r.values[i] = map[bool]int64{false: 0, true: 1}[v]
		case string:
			switch {
			case slices.Contains(integerColumns, key):
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					t.Fatalf("%s: %s=%q", path, key, v)
				}
				r.values[i] = n
			case slices.Contains(realColumns, key):
				f, err := strconv.ParseFloat(v, 64)
				if err != nil {
					t.Fatalf("%s: %s=%q", path, key, v)
				}
				r.values[i] = f
			default:
				r.values[i] = v
			}
		}
	}
	if a.NextStep != nil {
		r.at.String, r.at.Valid = a.NextStep.At, true
		r.what.String, r.what.Valid = a.NextStep.What, true
	}
	return r, true
}

func fixtureRows(t *testing.T) map[string]*applicationColumnsRow {
	t.Helper()
	rows := map[string]*applicationColumnsRow{}
	for _, dir := range []string{"../../fixtures", "../../examples"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.Name() != metaFile {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if r, ok := rowFromMeta(t, path, data); ok {
				rows[path] = r
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(rows) < 20 {
		t.Fatalf("only %d fixture records read", len(rows))
	}
	return rows
}

func TestTypedRowMatchesTextProjectionForEveryFixture(t *testing.T) {
	t.Parallel()
	for path, r := range fixtureRows(t) {
		assertTypedMatchesText(t, path, r)
	}
}

// awkward is what a damaged or hand-edited database can hold in a TEXT column.
var awkward = []string{"", " ", "\t", "x", " padded ", "a\nb", "a\rb", "q\"uote", `back\slash`, "#hash", "a: b", "{x}", "[x]",
	"'x'", "|", ">", "\x00", "\x1b[31m", "\u0085", " ", "\xff\xfe", "caf\xe9", "2026-01-02", "2026-13-40", "2026-01-02T09:30",
	"2026-01-02T09:00:00Z", "2026-01-02T09:00:00+24:00", "x, at: 2026", "true", "false", "1", "-1", "+5", "1.5", "Strong",
	"Good", "Lead", "Applied", "lead", "expired", "required", "omitted", "year", "AUD", "https://example.test/x"}

// mutate changes one part of a valid row to an awkward value.
func mutate(rng *rand.Rand, base *applicationColumnsRow) *applicationColumnsRow {
	r := *base
	r.values = slices.Clone(base.values)
	r.contacts = slices.Clone(base.contacts)
	r.history = slices.Clone(base.history)
	pick := func() string { return awkward[rng.IntN(len(awkward))] }
	for range 1 + rng.IntN(3) {
		switch rng.IntN(7) {
		case 0:
			r.track = pick()
		case 1, 2:
			i := rng.IntN(len(r.values))
			key := applicationColumns[i]
			switch {
			case rng.IntN(6) == 0:
				r.values[i] = nil
			case slices.Contains(integerColumns, key):
				r.values[i] = int64(rng.IntN(5) - 1)
			case slices.Contains(realColumns, key):
				r.values[i] = []float64{0, 1.5, -2, 120000, 1e21}[rng.IntN(5)]
			default:
				r.values[i] = pick()
			}
		case 3:
			r.at.String, r.at.Valid = pick(), rng.IntN(4) != 0
			r.what.String, r.what.Valid = pick(), true
		case 4:
			c := Contact{Name: pick(), Role: pick(), Email: pick(), URL: pick()}
			if rng.IntN(3) == 0 {
				c = Contact{}
			}
			r.contacts = append(r.contacts, c)
		case 5:
			r.history = append(r.history, StatusEntry{Status: pick(), At: pick(), Approx: rng.IntN(2) == 0})
		case 6:
			r.submission, r.ownerInterest = pick(), Rating(pick())
		}
	}
	return &r
}

func TestTypedRowMatchesTextProjectionForDamagedRows(t *testing.T) {
	t.Parallel()
	rows := fixtureRows(t)
	paths := slices.Sorted(func(yield func(string) bool) {
		for p := range rows {
			if !yield(p) {
				return
			}
		}
	})
	rng := rand.New(rand.NewPCG(10, 33))
	malformed := 0
	for i := range 20000 {
		r := mutate(rng, rows[paths[i%len(paths)]])
		assertTypedMatchesText(t, strconv.Itoa(i), r)
		if r.application("/ws/jobs/SWE/x").Malformed != nil {
			malformed++
		}
	}
	if malformed < 2000 {
		t.Fatalf("only %d of the damaged rows were refused; the test no longer damages rows", malformed)
	}
}

func TestTypedRowReportsBrokenHistory(t *testing.T) {
	t.Parallel()
	rows := fixtureRows(t)
	for _, r := range rows {
		// No history is what an old Workspace's empty status_log imports as.
		empty := *r
		empty.history = nil
		if a := empty.application("/ws/jobs/SWE/x"); a.Malformed != nil || a.Status != StatusLead {
			t.Fatalf("empty history read as %s, %v", a.Status, a.Malformed)
		}
		gap := applicationColumnsRow{values: r.values, track: r.track}
		gap.addHistory(1, StatusEntry{Status: StatusLead, At: "2026-01-02"})
		gap.addHistory(3, StatusEntry{Status: StatusDraft, At: "2026-01-03"})
		if a := gap.application("/ws/jobs/SWE/x"); a.Malformed == nil || !strings.Contains(a.Malformed.Error(), "incomplete Status history") {
			t.Fatalf("history with a gap read as %v", a.Malformed)
		}
		return
	}
}
