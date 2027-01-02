package store

import "testing"

func TestProfileListKeepsWhatIsAroundIt(t *testing.T) {
	t.Parallel()
	const text = "# Rules\n\n<!-- how to -->\n* One\n  still one\n* Two\n"
	l, ok := ParseProfileList(text)
	if !ok || len(l.Items) != 2 || l.Items[0] != "One still one" {
		t.Fatalf("read %v, %#v", ok, l)
	}
	if l.Text() != text {
		t.Errorf("unchanged, it reads %q", l.Text())
	}
	l.Add("Three")
	l.Remove(1)
	if want := "# Rules\n\n<!-- how to -->\n* One\n  still one\n* Three\n"; l.Text() != want {
		t.Errorf("changed to %q, want %q", l.Text(), want)
	}
	words, ok := ParseProfileList("Go, SQL,\nNode.js")
	if !ok || !words.Commas || len(words.Items) != 3 {
		t.Fatalf("words read %v, %#v", ok, words)
	}
	words.Add("Rust")
	words.Remove(0)
	if got := words.Text(); got != "SQL, Node.js, Rust" {
		t.Errorf("words changed to %q", got)
	}
	for _, other := range []string{"", "Some prose.", "Languages: Go, SQL", "- One\n\nText after", "- One\n  - nested", "- One\n## Two"} {
		if _, ok := ParseProfileList(other); ok {
			t.Errorf("%q is not only a list", other)
		}
	}
	first, ok := NewProfileList("<!-- how to -->", false)
	if !ok {
		t.Fatal("an empty part takes a first line")
	}
	first.Add("One")
	if got := first.Text(); got != "<!-- how to -->\n\n- One" {
		t.Errorf("the first line makes %q", got)
	}
}

func TestProfileTable(t *testing.T) {
	t.Parallel()
	const head = "| Track | Headline |\n| :-- | :-- |"
	text := head + "\n| SWE | Backend \\| API |"
	table, ok := ParseProfileTable(text, "")
	if !ok || len(table.Rows) != 1 || table.Rows[0].Value != "Backend | API" {
		t.Fatalf("read %v, %#v", ok, table)
	}
	if table.Text() != text {
		t.Errorf("unchanged, it reads %q", table.Text())
	}
	if _, ok := ParseProfileTable(text+"\n\nA note.", head); ok {
		t.Error("a table with a note is not only a table")
	}
	empty, ok := ParseProfileTable("", head)
	if !ok {
		t.Fatal("an empty part takes a first row")
	}
	empty.Rows = append(empty.Rows, ProfilePair{"SWE", "Engineer"})
	if got := empty.Text(); got != head+"\n| SWE | Engineer |" {
		t.Errorf("the first row makes %q", got)
	}
}
