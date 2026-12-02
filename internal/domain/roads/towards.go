package roads

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	spaces = regexp.MustCompile(`\s+`)
	// subtitleArrow is the road operator's "X -> Y": the arrow is one or
	// more dashes and ">".
	subtitleArrow = regexp.MustCompile(`^(.+?)\s*-+>\s*(.+)$`)
	// towardArrow is "X → Y" (or "->"), and towardWord "… Richtung Y" up to
	// a clause, as the platform's entries read a direction text.
	towardArrow = regexp.MustCompile(`^(.+?)\s*(?:-+>|→)\s*(.+)$`)
	towardWord  = regexp.MustCompile(`\bRichtung\s+([^,;()]+?)(?:\s+(?:zwischen|in Höhe|bei|an der|am)\b|[,;(]|$)`)
	bothWays    = regexp.MustCompile(`(?i)beide(n)? Richtung`)
)

// OperatorTowards is the destination the road operator's subtitle signs
// ("Frankfurt -> Köln" is towards Köln), as the platform's motorway page
// says "Richtung Köln": the subtitle with its spaces collapsed, at most 100
// characters, read as "X -> Y"; then its "Y" (or the "Y" of "… Richtung
// Y"), at most 60 characters. Nil when it signs none, or both directions.
func OperatorTowards(subtitle *string) *string {
	if subtitle == nil {
		return nil
	}
	s := strings.TrimSpace(spaces.ReplaceAllString(*subtitle, " "))
	m := subtitleArrow.FindStringSubmatch(s)
	if m == nil || utf16Len(s) > 100 {
		return nil
	}
	t := strings.TrimSpace(spaces.ReplaceAllString(m[1]+" → "+m[2], " "))
	if bothWays.MatchString(t) {
		return nil
	}
	to := ""
	if a := towardArrow.FindStringSubmatch(t); a != nil {
		to = a[2]
	} else if w := towardWord.FindStringSubmatch(t); w != nil {
		to = w[1]
	}
	to = strings.TrimSpace(to)
	if to == "" || utf16Len(to) > 60 {
		return nil
	}
	return &to
}

// utf16Len is the length of s as the platform's pages count it, in UTF-16
// code units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if utf8.RuneLen(r) == 4 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
