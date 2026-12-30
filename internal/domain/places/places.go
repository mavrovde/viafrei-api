// Package places is the places context: a named place a feature can be asked
// around.
package places

import (
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// Kind is the kind of a place.
type Kind string

// Other is the kind of a place whose stored kind the service cannot map.
const Other Kind = "other"

// Kinds lists every kind an answer can carry.
var Kinds = []Kind{"municipality", "district", "locality", "region", "state", "station_area", KindMotorway, KindJunction, KindPostcode, Other}

// KindMotorway and KindJunction are the gazetteer's motorway places (G5), as
// the platform's place search lists them: a motorway by its number, a
// junction by its name ("AK Hilden (A3)"). A text that starts with a
// junction word asks for a junction (JunctionCore).
const (
	KindMotorway Kind = "motorway"
	KindJunction Kind = "junction"
)

// MapKind maps a stored kind code (ENV-051).
func MapKind(raw string) Kind {
	if i := slices.Index(Kinds[:len(Kinds)-1], Kind(raw)); i >= 0 {
		return Kinds[i]
	}
	return Other
}

// Place is one place.
type Place struct {
	ID       string
	Name     string
	Kind     Kind
	Location geo.Point
	// RegionCode is the official key of the district or Land it lies in;
	// nil when not recorded.
	RegionCode *string
	// OfficialKey is the place's own official key (a Gemeinde's eight
	// digits); nil when not recorded.
	OfficialKey *string
	// NameEn is the place's English name where it differs from Name; nil
	// else.
	NameEn *string
	// Kreis is the Kreis it lies in, in German (KreisOf); nil when none can
	// be named. KreisFamily is the family that named it, empty when none did.
	Kreis       *string
	KreisFamily string
	// DistanceM is the distance from the asked position; nil without one.
	DistanceM *int
	Family    string
	// PartOfKey is the Gemeinde key of the municipality a city district
	// (kind locality) is part of, and PartOf that municipality's name; nil
	// for any other place or when not recorded.
	PartOfKey *string
	PartOf    *string
	// Population is the place's population where the gazetteer holds one
	// above zero; nil else.
	Population *int
	// Slug is, for a municipality with a place page, that page's slug (the
	// place slug of its eight-digit key); nil for any other place.
	Slug *string
	// GeonameID is, for a city district (kind locality, a GeoNames row
	// with the municipality it is part of), its GeoNames id, the key the
	// platform's district picker names it by; nil for any other place.
	GeonameID *int
	// Postcode is, for a postcode (kind postcode), its five digits; nil for
	// any other place.
	Postcode *string
	// LastReported is when its register last listed it, once it does no
	// longer and still answers its page (pages.gone_after); nil while it
	// lists it.
	LastReported *time.Time
}

// GemeindeKey is the key the place's Kreis is named from: its own official
// key, else the key of the municipality it is part of.
func (p Place) GemeindeKey() *string {
	if p.OfficialKey != nil {
		return p.OfficialKey
	}
	return p.PartOfKey
}

// agsForm is the form of an official key that is an AGS, as the platform
// tells one (a fixture's "HE" is not).
var agsForm = regexp.MustCompile(`^[0-9]{2,12}$`)

// AGS is the place's official key when it is an AGS (Amtlicher
// Gemeindeschlüssel, or the leading part a Land or a district carries), as
// the platform states a place's key; nil else.
func (p Place) AGS() *string {
	if p.OfficialKey == nil || !agsForm.MatchString(*p.OfficialKey) {
		return nil
	}
	return p.OfficialKey
}

// Query asks for the places that answer a name: Text as typed (folded as
// the contract folds it), of one Kind (empty: any), ranked by distance
// from At when given and kept within RadiusM of it when that is set; at
// most Limit.
type Query struct {
	Text string
	// Asked is the text as it was asked, where Text is a part of it
	// (SearchText).
	Asked   string
	Kind    Kind
	At      *geo.Point
	RadiusM int
	Limit   int
	// Region, when not empty, keeps only the places whose key of the
	// region they lie in starts with it: a Land's two digits or a Kreis's
	// five (the leading digits of the AGS).
	Region string
	// GeonameID, when not zero, asks for the one city district with this
	// GeoNames id instead of a name (#385): the key the platform's district
	// picker names it by (dst:<geonameid>). Text, Kind, At, RadiusM and
	// Region are then unused.
	GeonameID int
}

// ErrNotFound means no place of a permitted family has the id.
var ErrNotFound = errors.New("places: no such place")

// ErrGone is the page slug of a place its register closed longer than
// pages.gone_after ago.
var ErrGone = errors.New("places: the place no longer exists")
