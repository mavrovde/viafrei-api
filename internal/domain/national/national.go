// Package national holds the national picture: the counts and boards the
// site's home tiles, its live map and its national pages state for the whole
// of Germany, each read from the families of one domain.
package national

import (
	"slices"
	"time"
)

// The sections of the national picture.
const (
	SectionSituations  = "situations"  // road situations in force, by kind
	SectionStates      = "states"      // road situations in force, by Land
	SectionFuel        = "fuel"        // current prices, by grade
	SectionCharging    = "charging"    // charging sites and points, by family
	SectionParking     = "parking"     // parking sites, by kind
	SectionFacilities  = "facilities"  // station lifts and escalators, by kind and state
	SectionPunctuality = "punctuality" // regional punctuality, by area
	SectionWarnings    = "warnings"    // weather warnings in force, by level
)

// Domains are the domains the national picture reads, in answer order.
var Domains = []string{"roads", "energy", "parking", "transit", "accessibility", "weather"}

// Read is one domain's rows, and the instant they were read at when they
// come from a kept read (#365); zero when read at the instant asked.
type Read struct {
	Rows   []Row
	ReadAt time.Time
}

// Row is one figure of a section, of one family.
type Row struct {
	Section string
	// Key is what the figure counts: a kind, a Land, a grade, an area.
	Key    string
	Name   *string
	Family string
	// N is the count; M a second count (charge points, stations, late
	// trips, areas, the situations on motorways, a parking kind's spaces),
	// nil when the section has none.
	N int
	M *int
	// Low and Mid are a grade's cheapest and median current price, or an
	// area's median delay in seconds (Mid).
	Low, Mid *float64
	// Slug is, on a punctuality row of a kreisfreie Stadt (level city), its
	// place page's slug (the Gemeinde of its Kreis key and 000); nil on
	// every other row and section.
	Slug *string
	// Lists are, on a figure of lifts and escalators, the families of the
	// lists it was counted from (its units', their stations'), beside Family,
	// the source of their state: each is credited where it may be read.
	Lists []string
}

// Credits are Families and the families of the rows' Lists that permits lets
// through, each once.
func Credits(rows []Row, permits func(family string) bool) []string {
	out := Families(rows)
	for _, r := range rows {
		for _, f := range r.Lists {
			if permits(f) && !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// Families are the families of rows, each once, in order of first
// appearance.
func Families(rows []Row) []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range rows {
		if !seen[r.Family] {
			seen[r.Family] = true
			out = append(out, r.Family)
		}
	}
	return out
}
