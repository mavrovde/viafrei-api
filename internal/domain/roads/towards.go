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
// characters, read as "X -> Y"; then the "Y" of "X → Y" (the first arrow
// of either kind), at most 60 characters in UTF-16 units. Nil when it signs none, or both directions.
func OperatorTowards(subtitle *string) *string {
	t := operatorDirection(subtitle)
	if t == "" || bothWays.MatchString(t) {
		return nil
	}
	// t is "X → Y", both sides non-empty: the arrow always reads it.
	to := strings.TrimSpace(towardArrow.FindStringSubmatch(t)[2])
	if utf16Len(to) > 60 {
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
