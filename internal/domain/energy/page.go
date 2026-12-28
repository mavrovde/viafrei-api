package energy

import (
	"errors"
	"regexp"
	"time"
)

// ErrNotFound is a filling station or charging site no permitted family
// holds, or one withdrawn.
var ErrNotFound = errors.New("energy: no such station or site")

// ErrGone is the former page slug of a charging site a permitted family
// held and has closed for longer than pages.gone_after.
var ErrGone = errors.New("energy: the charging site is closed")

// Former is what a charging page slug named, or names: the site's id, ""
// when its row is missing; its source, "" for a slug nobody had and for a site
// that is not the asker's to know; when it was closed, nil while it is open
// and when its row is missing behind a present address; the last page slug of a
// closed one, nil else; and when its source stops answering, nil for one that
// is not ended.
//
// Of a fuel page slug (FormerFuelStation) ID is "" for a slug nobody had or
// that is not the asker's to know, Family is "" when the station's row is
// missing, and LastSlug is its present page slug, open or withdrawn: nothing else
// of the station leaves the read.
type Former struct {
	ID       string
	Family   string
	ClosedAt *time.Time
	LastSlug *string
	// AnswersUntil is SiteSource.AnswersUntil, of a charging site alone.
	AnswersUntil *time.Time
}

// Address is a station's published postal address; each part nil when not
// published.
type Address struct {
	Street, HouseNumber, Postcode, City *string
}

// FuelStationPage is one filling station read by its id, as the site's
// station page and its price block state it: the station with its address
// and its newest price per grade inside the held window (fuel.price_held).
//
// LastReported is set for a station its source lists no more, while its page
// answers its last facts: when the source last reported it. Such a station has
// no price, opening state or hours.
type FuelStationPage struct {
	FuelStation
	Address      Address
	LastReported *time.Time
}

// SlugMax is the longest page slug.
const SlugMax = 80

// pageSlug is a page slug's shape: lower-case words of letters and digits
// joined by single hyphens.
var pageSlug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// internalID is a run of five or more digits: a path holding one names an
// internal id (a postcode, a numeric key), never a page.
var internalID = regexp.MustCompile(`[0-9]{5,}`)

// pageKey is the ten-letter key a keyed slug ends with.
var pageKey = regexp.MustCompile(`(?:^|-)([a-z]{10})$`)

// IsPageSlug tells whether s can be a page slug at all: the shape, at most
// SlugMax characters, no internal id.
func IsPageSlug(s string) bool {
	return len(s) <= SlugMax && pageSlug.MatchString(s) && !internalID.MatchString(s)
}

// PageKeyOfSlug is the ten-letter key a keyed slug ends with; "" when it
// ends with none.
func PageKeyOfSlug(s string) string {
	if !IsPageSlug(s) {
		return ""
	}
	if m := pageKey.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}
