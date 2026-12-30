package store

import (
	"fmt"
	"strings"
	"unicode"
)

// WindowsPDFName escapes characters that cannot appear in a Windows PDF filename.
// Escaping the percent sign keeps an escape distinct from the same text typed literally.
func WindowsPDFName(name string) string {
	stem := strings.TrimSuffix(name, pdfExt)
	last := len(strings.TrimRight(stem, ". "))
	first, _, _ := strings.Cut(name, ".")
	first = strings.TrimRight(first, " ")
	device := deviceName.MatchString(name) || strings.EqualFold(first, "CONIN$") || strings.EqualFold(first, "CONOUT$")
	var encoded strings.Builder
	for i, r := range stem {
		if (device && i == 0) || i >= last || strings.ContainsRune(`%<>:"/\|?*`, r) || unicode.IsControl(r) {
			fmt.Fprintf(&encoded, "%%%02X", r)
		} else {
			encoded.WriteRune(r)
		}
	}
	if encoded.Len() == 0 {
		return "%empty" + pdfExt
	}
	return encoded.String() + pdfExt
}
