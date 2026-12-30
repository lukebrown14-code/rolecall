package store

import (
	"regexp"
	"strings"
	"unicode"
)

const windowsPDFSeparators = `<>:/\|?*`

var pdfSeparatorRun = regexp.MustCompile(`[ \p{Cc}<>:/\\|?*-]+`)

// WindowsPDFName makes a generated PDF filename readable and valid on Windows.
func WindowsPDFName(name string) string {
	name = strings.TrimRight(name, ". ")
	stem := strings.TrimRight(strings.TrimSuffix(name, pdfExt), ". ")
	stem = strings.ReplaceAll(stem, `"`, "'")
	var clean strings.Builder
	end := 0
scan:
	for _, span := range pdfSeparatorRun.FindAllStringIndex(stem, -1) {
		start, next := span[0], span[1]
		clean.WriteString(stem[end:start])
		run := stem[start:next]
		switch {
		case strings.ContainsAny(run, windowsPDFSeparators):
			if strings.Trim(stem[next:], ". -") == "" {
				end = len(stem)
				break scan
			}
			if start > 0 {
				clean.WriteString(" - ")
			}
		case strings.ContainsFunc(run, unicode.IsControl):
			if start > 0 && next < len(stem) {
				clean.WriteByte(' ')
			}
		default:
			clean.WriteString(run)
		}
		end = next
	}
	clean.WriteString(stem[end:])
	stem = strings.TrimRight(clean.String(), ". ")
	if stem == "" {
		stem = "Document"
	}
	first, _, _ := strings.Cut(stem, ".")
	first = strings.TrimRight(first, " ")
	if deviceName.MatchString(stem) || strings.EqualFold(first, "CONIN$") || strings.EqualFold(first, "CONOUT$") {
		stem = first + "_" + stem[len(first):]
	}
	return stem + pdfExt
}
