package rules

import (
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

// ZoneCity is the curated zone list's entry for an asked city, as the
// platform's driving rules name it: an entry, or the asked city uncovered,
// which is not that the city has no zone.
type ZoneCity struct {
	// Name is the entry's name, or the asked city when none speaks for it.
	Name string
	// Zone is the entry's description of its zone; nil for no entry.
	Zone *string
	// ExcludedText is why the zone's data is not published, on an excluded
	// entry; nil on any other.
	ExcludedText *string
	// ToVerify is the entry's open doubt, the bare clause, and ToVerifyNote
	// that doubt as the platform tells a reader of it; both nil when the
	// entry has none.
	ToVerify, ToVerifyNote *string
	// Plakette is the plaque the zone takes; nil when none is stated.
	Plakette *string
	// Covered is whether the list holds an entry whose zone it states.
	Covered bool
	// Excluded is an entry that deliberately states no zone: the zone's
	// data is under a licence we may not pass on (the platform's excluded
	// sentence).
	Excluded bool
	// LiftedOn is the day the entry says the zone was lifted; nil for a
	// zone in force or no entry.
	LiftedOn *time.Time
	// ReviewedOn, SourceName and SourceURL are the entry's last review and
	// its source; nil for no entry.
	ReviewedOn            *time.Time
	SourceName, SourceURL *string
	// Caveat is the condition an answer for a city with no entry states:
	// that no zone held is not that there is none. Empty for an entry.
	Caveat string
}

// NormaliseCity folds a city's name as the curated list keys its entries
// and aliases: lower case, umlauts and ß spelt out, accents dropped, the
// letters a to z only.
func NormaliseCity(s string) string {
	s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CityOf is the answer for the asked city given the list's entry for it,
// nil for none; the caveat is in language ("en", or German otherwise).
func CityOf(asked string, e *ListEntry, language string) ZoneCity {
	if e == nil {
		return ZoneCity{Name: asked, Caveat: NoBoundaryCaveat(asked, language)}
	}
	reviewed := e.ReviewedOn
	zone, excluded, doubt := e.Zone.De, e.Excluded.De, e.ToVerify.De
	if language == "en" {
		zone, excluded, doubt = e.Zone.En, e.Excluded.En, e.ToVerify.En
	}
	c := ZoneCity{Name: e.Name, Zone: &zone, Plakette: e.Plaque, Covered: e.Covered, Excluded: !e.Covered, ExcludedText: excluded, LiftedOn: e.LiftedOn,
		ReviewedOn: &reviewed, SourceName: &e.SourceName, SourceURL: &e.SourceURL, ToVerify: doubt}
	if doubt != nil {
		note := UnverifiedNote(*doubt, language)
		c.ToVerifyNote = &note
	}
	return c
}

// UnverifiedNote is what the platform tells a reader of an entry's open
// doubt: which detail, and to read it at the source; in language ("en", or
// German otherwise).
func UnverifiedNote(doubt, language string) string {
	if language == "en" {
		return "not confirmed: " + doubt + " — check the source"
	}
	return "nicht bestätigt: " + doubt + " — bitte an der Quelle nachlesen"
}

// NoBoundaryCaveat is the condition the platform states for a place it
// holds no zone for, in language ("en", or German otherwise).
func NoBoundaryCaveat(where, language string) string {
	if language == "en" {
		return "Caution: we hold no low-emission-zone boundary for " + where + ". That does NOT mean you may drive there without a plaque — there may be a zone; the signs (sign 270.1) decide, and the Umweltbundesamt keeps the complete list of zones."
	}
	return "Achtung: Für " + where + " liegt uns keine Umweltzonen-Grenze vor. Daraus folgt NICHT, dass Sie dort ohne Plakette fahren dürfen — es kann dort eine Umweltzone geben; maßgeblich ist die Beschilderung (Zeichen 270.1), die vollständige Liste der Zonen führt das Umweltbundesamt."
}
