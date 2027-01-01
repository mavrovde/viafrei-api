package places

import (
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// Nameless is whether nothing names the place: no name, no operator, no brand.
func (h PoiHit) Nameless() bool { return h.Name == nil && h.Operator == nil && h.Brand == nil }

// operatorWords say why nobody is named, in German and English: nothing at all
// is known of a place whose street is not either.
var operatorWords = map[string][2]string{
	placefacts.OperatorWithheld: {"Betreiber wird nicht angezeigt", "operator not shown"},
	placefacts.OperatorPrivate:  {"privat betrieben", "privately run"},
	"":                          {"Betreiber unbekannt", "operator unknown"},
	"details":                   {"Einzelheiten unbekannt", "details are unknown"},
}

// called is what a place is called: its own name; without one its kind, its
// operator or else its brand, and its street, or that nobody is named.
func (h PoiHit) called(lang string) string {
	if h.Name != nil {
		return *h.Name
	}
	parts := []*string{sp(poiCategoryWord(h.Category, h.CategoryValue, lang)), h.Operator}
	if h.Operator == nil {
		parts[1] = h.Brand
	}
	street := StreetLine(h.Street, h.HouseNumber)
	parts = append(parts, street)
	if h.Nameless() {
		mark := h.Mark
		if mark == "" && street == nil {
			mark = "details"
		}
		parts = append(parts, sp(operatorWords[mark][langIdx(lang)]))
	}
	return strings.Join(present(parts), ", ")
}

func isSamePoi(a, b PoiHit) bool {
	if a.Category != b.Category && a.Category != "building" && b.Category != "building" {
		return false
	}
	if a.Name == nil || b.Name == nil || normalizeName(*a.Name) != normalizeName(*b.Name) {
		return false
	}
	return objectMetres(a.Lat, a.Lon, b.Lat, b.Lon) <= sameObjectM || samePoiAddress(a, b)
}
