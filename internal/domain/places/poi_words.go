package places

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

// What the text of a search for a place of interest says beside a name: a kind
// of place ("Apotheke", "trade fair"), which a place is by its tags and not by
// its words, or a company with its legal form ("adesso SE"), which few write on
// the door.

// PoiKindRead is the read of the places that are of the kind the text of q
// names, where it names a kind and nothing else (the resolver's own words of the
// kinds): in the town, or around the position as far as the resolver looks for a
// kind. ok is false for any other text, for a search of the whole country, and
// where the category asked holds none of the kind.
func PoiKindRead(q PoiQuery) (read PoiRead, ok bool) {
	needle := normalizeName(q.Name)
	kind := kindOf(words(needle))
	if kind == nil || !kind.pure || q.In == "" && q.At == nil {
		return PoiRead{}, false
	}
	tags := slices.DeleteFunc(slices.Clone(kind.tags), func(t tag) bool { return q.Category != "" && t[0] != q.Category })
	if len(tags) == 0 {
		return PoiRead{}, false
	}
	raw := strings.TrimSpace(q.Name)
	cats, vals := tagParams(tags)
	mv, mp := mustParams(kind.must)
	if q.In != "" {
		town := normalizeName(q.In)
		expanded, _ := transliterateDigraphs(town)
		return PoiRead{PoiCategoryByPlace, []any{needle, raw, town, expanded, cats, vals, PoiReach + 1, mv, mp}}, true
	}
	return PoiRead{PoiCategoryNearest, []any{needle, raw, q.At.Lon, q.At.Lat, math.Min(float64(q.RadiusM), categoryRadiusM), cats, vals, PoiReach + 1, mv, mp}}, true
}

// HitKeys are the keys of the hits, in their order, and how far each lies from
// the position, in whole metres, where the read asked one.
func HitKeys(hits []PoiHit) (keys []int64, distanceM map[int64]*int) {
	distanceM = map[int64]*int{}
	for _, h := range hits {
		// The id of a hit is the key of its row, a number.
		key, _ := strconv.ParseInt(h.ID, 10, 64)
		keys = append(keys, key)
		if h.DistanceM != nil {
			m := int(math.Round(*h.DistanceM))
			distanceM[key] = &m
		}
	}
	return keys, distanceM
}

// WithoutLegalForm is a company's name, folded, without the legal form it ends
// with (legalCore); ok is false for a name that ends with none, or is hardly
// more.
func WithoutLegalForm(name string) (bare string, ok bool) {
	folded := normalizeName(name)
	bare = legalCore(folded)
	return bare, bare != folded && runeLen(bare) >= 3
}

// SameCompany are the places among found whose name, brand or operator is the
// company bare (WithoutLegalForm), with a legal form or without.
func SameCompany(found []Poi, bare string) []Poi {
	return slices.DeleteFunc(slices.Clone(found), func(p Poi) bool {
		return !slices.ContainsFunc([]*string{p.Name, p.Brand, p.Operator}, func(n *string) bool {
			return n != nil && legalCore(normalizeName(*n)) == bare
		})
	})
}

// JoinPois are the places of found, then those of more that it does not hold:
// around a position the nearest first, else in that order.
func JoinPois(found, more []Poi) []Poi {
	out := slices.Clone(found)
	have := map[int64]bool{}
	for _, p := range found {
		have[p.Key] = true
	}
	for _, p := range more {
		if !have[p.Key] {
			have[p.Key] = true
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b Poi) int {
		if a.DistanceM == nil || b.DistanceM == nil {
			return 0
		}
		return *a.DistanceM - *b.DistanceM
	})
	return out
}
