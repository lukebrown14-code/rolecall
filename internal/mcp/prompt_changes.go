package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// What a change would lose, as lines of a question (prompts.go). A tool that replaces a whole
// record, category or list clears what the call leaves out, so each value is compared with
// the one the Workspace holds: a value cleared or changed is shown with the old one, and one
// that stays as it is, is not shown.

// lineKind orders the lines of a question, so that shortening it leaves out what is lost last.
type lineKind int

const (
	lineCleared lineKind = iota
	lineContext
	lineChanged
	lineAdded
)

// line is one line of a question. count is how many changes it tells of.
type line struct {
	kind  lineKind
	text  string
	count int
}

func contextLines(texts []string) []line {
	var lines []line
	for _, text := range texts {
		lines = append(lines, line{lineContext, text, 1})
	}
	return lines
}

// plain is v as JSON gives it, numbers kept as they are written.
func plain(v any) (out any, err error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return out, dec.Decode(&out)
}

// isEmpty reports a value that says nothing. false says something.
func isEmpty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

func sameValue(a, b any) bool { return valueKey(a) == valueKey(b) }

// valueKey is v's JSON, which two equal values share.
func valueKey(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%#v", v)
	}
	return string(raw)
}

// differences are the lines that say how is differs from was, for the argument or setting
// called name: one for each value in an object, and the items a list loses and gains.
func differences(name string, was, is any) []line {
	if isEmpty(was) && isEmpty(is) || sameValue(was, is) {
		return nil
	}
	oldFields, oldObject := was.(map[string]any)
	newFields, newObject := is.(map[string]any)
	if (oldObject || isEmpty(was)) && (newObject || isEmpty(is)) && (oldObject || newObject) {
		all := map[string]bool{}
		for key := range oldFields {
			all[key] = true
		}
		for key := range newFields {
			all[key] = true
		}
		delete(all, "revision")
		var lines []line
		for _, key := range slices.Sorted(maps.Keys(all)) {
			lines = append(lines, differences(name+"."+key, oldFields[key], newFields[key])...)
		}
		return lines
	}
	oldItems, oldList := was.([]any)
	newItems, newList := is.([]any)
	if (oldList || isEmpty(was)) && (newList || isEmpty(is)) && (oldList || newList) {
		return listDifferences(name, oldItems, newItems)
	}
	return valueDifference(argumentName(name), was, is)
}

// valueDifference is differences for one value, called label in the server's own words.
func valueDifference(label string, was, is any) []line {
	switch {
	case isEmpty(was) && isEmpty(is) || sameValue(was, is):
		return nil
	case isEmpty(is):
		return []line{{lineCleared, label + ": cleared, was " + quotedValue(was), 1}}
	case isEmpty(was):
		return []line{{lineAdded, label + ": " + quotedValue(is), 1}}
	}
	now, before := quotedValue(is), quotedValue(was)
	if a, ok := is.(string); ok {
		if b, ok := was.(string); ok {
			now, before = quotedPair(a, b)
		}
	}
	return []line{{lineChanged, label + ": " + now + ", was " + before, 1}}
}

func listDifferences(name string, was, is []any) []line {
	label := argumentName(name)
	if !namesItsItems(was) || !namesItsItems(is) {
		if len(was) == 0 {
			return []line{{lineAdded, label + ": " + quotedList(is), len(is)}}
		}
		lines := append(itemLines(lineCleared, label, removal(is), without(was, is)), itemLines(lineAdded, label, "adds ", without(is, was))...)
		return orReordered(label, lines)
	}
	// Items with a name are the same item under the same name, whatever else they hold.
	names := func(items []any) (out []any) {
		for _, item := range items {
			out = append(out, item.(map[string]any)[argName])
		}
		return out
	}
	oldNames, newNames := names(was), names(is)
	lines := itemLines(lineCleared, label, removal(is), without(oldNames, newNames))
	for i, item := range is {
		now := maps.Clone(item.(map[string]any))
		var before map[string]any
		if at := slices.Index(oldNames, newNames[i]); at >= 0 {
			before = maps.Clone(was[at].(map[string]any))
		} else {
			lines = append(lines, itemLines(lineAdded, label, "adds ", newNames[i:i+1])...)
		}
		delete(now, argName)
		delete(before, argName)
		lines = append(lines, differences(name+"."+newNames[i].(string), before, now)...)
	}
	return orReordered(label, lines)
}

// removal says what a list that now holds is lost.
func removal(is []any) string {
	if len(is) == 0 {
		return "cleared, was "
	}
	return "removes "
}

func orReordered(label string, lines []line) []line {
	if len(lines) == 0 {
		return []line{{lineChanged, label + ": the same items in another order", 1}}
	}
	return lines
}

// itemLines names every one of items, maxAskedList to a line.
func itemLines(kind lineKind, label, verb string, items []any) []line {
	var lines []line
	for some := range slices.Chunk(items, maxAskedList) {
		lines = append(lines, line{kind, label + ": " + verb + quotedList(some), len(some)})
	}
	return lines
}

// without is the items not in others. An item there twice is matched twice.
func without(items, others []any) []any {
	left := map[string]int{}
	for _, item := range others {
		left[valueKey(item)]++
	}
	var out []any
	for _, item := range items {
		if key := valueKey(item); left[key] > 0 {
			left[key]--
		} else {
			out = append(out, item)
		}
	}
	return out
}

// namesItsItems reports that each of items is an object with a name of its own.
func namesItsItems(items []any) bool {
	seen := map[string]bool{}
	for _, item := range items {
		fields, _ := item.(map[string]any)
		name, _ := fields[argName].(string)
		if name == "" || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

// quotedPair is a new and an old text, each as quoted gives it. When one is too long to show
// whole, both are shown from just before they differ, as their openings may be the same.
func quotedPair(is, was string) (now, before string) {
	a, b := shownRunes(is), shownRunes(was)
	if slices.Equal(a, b) {
		return quoted(is) + " (only spacing or hidden characters differ)", quoted(was)
	}
	const lead = 40
	same := 0
	for same < min(len(a), len(b)) && a[same] == b[same] {
		same++
	}
	start := same - lead
	if max(len(a), len(b)) <= maxAskedValue || start <= 0 {
		return quoted(is), quoted(was)
	}
	part := func(text []rune) string {
		end := min(start+maxAskedValue, len(text))
		more := ""
		if end < len(text) {
			more = "…"
		}
		return fmt.Sprintf("\"…%s%s\" (shortened: from where they differ, %d of %d characters)", strings.TrimSpace(string(text[start:end])), more, end-start, len(text))
	}
	return part(a), part(b)
}
