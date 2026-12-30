package energy

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// ErrIndexNotComputed is the energy index before its first read after a start.
var ErrIndexNotComputed = errors.New("energy: the index of charging sites and filling stations is not computed yet")

// ErrUnknownTown is a municipality key of no open Gemeinde.
var ErrUnknownTown = errors.New("energy: no Gemeinde of this key")

// noTown is the town of an object whose address names none that lies near it.
const noTown = -1

// IndexTown is a Gemeinde of the index, with the point it is placed at.
type IndexTown struct {
	AGS, Name string
	At        geo.Point

	sites, stations []int32
}

// IndexPoints are the points of a site that state the same, N of them.
type IndexPoints struct {
	N int32
	// Kw is their power; 0 when none is stated.
	Kw float64
	// plugs and terms are the places in Connectors and Terms of what they
	// have and hold, a bit each.
	plugs, terms uint8
	// class and reason are the places of their Ranking's in PowerClasses and
	// UnrankedReasons, counted from 1; 0 for none.
	class, reason uint8
	added         bool
	// perKwh is their Ranking's, of a price dated priced, in Unix seconds.
	perKwh float64
	priced int64
}

// IndexPointsOf are n points that state the same as p, compared by c at now but
// for the age of their price, which a question of the index judges (priceAt).
func IndexPointsOf(p ChargePoint, n int, c Comparison, now time.Time) IndexPoints {
	r := c.rankUndated(p, now)
	if r.Reason == "" && r.PricedAt == nil {
		r.Reason = PriceDateNotStated
	}
	if r.Reason != "" {
		r.PerKwh, r.VATAdded = 0, false
	}
	out := IndexPoints{N: int32(n), class: place(PowerClasses, r.Class), reason: place(UnrankedReasons, r.Reason), added: r.VATAdded, perKwh: r.PerKwh} //nolint:gosec // the points of one site
	if p.MaxPowerKw != nil {
		out.Kw = *p.MaxPowerKw
	}
	// Only a price that is compared has an age to judge; the others are
	// counted together whatever their dates.
	if r.Reason == "" {
		out.priced = r.PricedAt.Unix()
	}
	for i, c := range Connectors {
		if slices.ContainsFunc(p.ConnectorTypes, func(v string) bool { return slices.Contains(PlugSpellings[c], v) }) {
			out.plugs |= 1 << i
		}
	}
	for i, t := range Terms {
		if slices.Contains(p.Terms, t) {
			out.terms |= 1 << i
		}
	}
	return out
}

// AddIndexPoints are ps and the points p, counted with those that state the
// same.
func AddIndexPoints(ps []IndexPoints, p IndexPoints) []IndexPoints {
	for i, v := range ps {
		if v.N = p.N; v == p {
			ps[i].N += p.N
			return ps
		}
	}
	return append(ps, p)
}

// place is where v is in of, counted from 1; 0 when it is not.
func place[T comparable](of []T, v T) uint8 {
	return uint8(slices.Index(of, v) + 1) //nolint:gosec // a list of a few values
}

// ReasonAt is why the points' price is not compared by c at now; empty when it
// is.
func (p IndexPoints) ReasonAt(c Comparison, now time.Time) UnrankedReason {
	if p.reason != 0 {
		return UnrankedReasons[p.reason-1]
	}
	at := time.Unix(p.priced, 0)
	return c.dated(&at, now)
}

// priceAt is whether the points publish a price per kWh, and whether it is
// compared at now.
func (p IndexPoints) priceAt(c Comparison, now time.Time) (published, ranked bool) {
	return p.reason != place(UnrankedReasons, NoPricePerKwh), p.ReasonAt(c, now) == ""
}

// IndexSite is one charging place of the charging site list: the records of
// one source at one coordinate.
type IndexSite struct {
	Family string
	// Records are the ids of its records, the one its page stands for first.
	Records []string
	Slug    string
	// Day is when its data last changed (the list's day); zero when unknown.
	Day         time.Time
	At          geo.Point
	OperatorKey string
	Points      []IndexPoints

	town int32
}

// PointCount is how many points the site has, and MaxKw their highest power, 0
// when none is stated.
func (s *IndexSite) PointCount() (n int) {
	for _, p := range s.Points {
		n += int(p.N)
	}
	return n
}

// MaxKw is the highest power of the site's points; 0 when none is stated.
func (s *IndexSite) MaxKw() (kw float64) {
	for _, p := range s.Points {
		kw = max(kw, p.Kw)
	}
	return kw
}

// IndexStation is one open filling station.
type IndexStation struct {
	ID, Family string
	At         geo.Point

	town int32
}

// Index holds every charging place and open filling station with its town, as
// one background read gives them: what a question about a whole town, or in an
// order other than the distance, is chosen from. It is never changed once made.
type Index struct {
	Sites    []IndexSite
	Stations []IndexStation

	towns []IndexTown
	byAGS map[string]int32
	// Compare is what the prices in it are compared by.
	Compare Comparison
}

// NewIndex is an index of the Gemeinden towns, its prices compared by c: each site is added with the
// town its address names (AddSite), each station likewise (AddStation).
func NewIndex(towns []IndexTown, c Comparison) *IndexBuilder {
	b := &IndexBuilder{x: &Index{Compare: c, towns: towns, byAGS: make(map[string]int32, len(towns))}, names: map[string][]int32{}, starts: map[string][]int32{}, told: map[string][]int32{}}
	for i, t := range towns {
		n := int32(i)
		b.x.byAGS[t.AGS] = n
		slug := catalogue.Slugify(t.Name)
		b.names[slug] = append(b.names[slug], n)
		for at := range slug {
			if slug[at] == '-' {
				b.starts[slug[:at]] = append(b.starts[slug[:at]], n)
			}
		}
	}
	return b
}

// IndexBuilder makes an Index.
type IndexBuilder struct {
	x *Index
	// names are the towns by the slug of their name, starts by each part of it
	// that ends at a word, told those a town's name may mean.
	names, starts, told map[string][]int32
}

// AddSite adds a charging place whose address names the town city.
func (b *IndexBuilder) AddSite(s IndexSite, city *string) {
	s.town = b.townOf(city, s.At)
	if s.town != noTown {
		t := &b.x.towns[s.town]
		t.sites = append(t.sites, int32(len(b.x.Sites))) //nolint:gosec // some hundred thousand sites
	}
	b.x.Sites = append(b.x.Sites, s)
}

// AddSites adds the charging places sites, the address of each naming the town
// at its place in cities; one without a record is left out. The index is made
// of sites itself, which the caller gives up: they are its first.
func (b *IndexBuilder) AddSites(sites []IndexSite, cities []*string) {
	b.x.Sites = sites[:0]
	for i, s := range sites {
		if len(s.Records) > 0 {
			b.AddSite(s, cities[i])
		}
	}
	clear(sites[len(b.x.Sites):])
}

// AddStation adds a filling station whose address names the town city.
func (b *IndexBuilder) AddStation(s IndexStation, city *string) {
	s.town = b.townOf(city, s.At)
	if s.town != noTown {
		t := &b.x.towns[s.town]
		t.stations = append(t.stations, int32(len(b.x.Stations))) //nolint:gosec // some ten thousand stations
	}
	b.x.Stations = append(b.x.Stations, s)
}

// Index is the index made.
func (b *IndexBuilder) Index() *Index { return b.x }

// townOf is the town that TownOf gives an object at at among every Gemeinde:
// only those city can mean are weighed.
func (b *IndexBuilder) townOf(city *string, at geo.Point) int32 {
	if city == nil {
		return noTown
	}
	means, ok := b.told[*city]
	if !ok {
		slug := catalogue.Slugify(*city)
		means = slices.Concat(b.names[slug], b.starts[slug])
		for i := range slug {
			if slug[i] == '-' {
				means = append(means, b.names[slug[:i]]...)
			}
		}
		b.told[strings.Clone(*city)] = means
	}
	cands := make([]TownCandidate, 0, len(means))
	for _, n := range means {
		t := b.x.towns[n]
		if m := geo.MetresBetween(at, t.At); m <= SiteTownMaxM {
			cands = append(cands, TownCandidate{AGS: t.AGS, Name: t.Name, DistanceM: m})
		}
	}
	slices.SortFunc(cands, func(a, b TownCandidate) int {
		return cmp.Or(cmp.Compare(a.DistanceM, b.DistanceM), cmp.Compare(a.AGS, b.AGS))
	})
	if t := TownOf(city, cands); t != nil {
		return b.x.byAGS[t.AGS]
	}
	return noTown
}

// IndexArea is the part of the index a question is about: a whole town, or a
// circle around a position; of the sources it may be answered from.
type IndexArea struct {
	// AGS is the town's municipality key; empty for a circle.
	AGS     string
	At      geo.Point
	RadiusM int
	Allows  func(family string) bool
}

// Town is the Gemeinde of the key ags.
func (x *Index) Town(ags string) (IndexTown, error) {
	if n, ok := x.byAGS[ags]; ok {
		return x.towns[n], nil
	}
	return IndexTown{}, ErrUnknownTown
}

// near reports whether p lies within m metres of at; the difference in latitude
// alone tells it of most points.
func near(at, p geo.Point, m float64) (float64, bool) {
	const metresPerDegree = 111_000
	if math.Abs(at.Lat-p.Lat)*metresPerDegree > m {
		return 0, false
	}
	d := geo.MetresBetween(at, p)
	return d, d <= m
}

// FoundSite is a charging place of an area, with what it is ordered by.
type FoundSite struct {
	*IndexSite
	DistanceM float64
	// Kw and Count are of the points the question keeps.
	Kw    float64
	Count int
	// PerKwh is the lowest compared price of the points kept; nil when none is
	// compared. Priced is whether one of them publishes a price at all.
	PerKwh *float64
	Priced bool
}

// sitesIn are the charging places of the area a.
func (x *Index) sitesIn(a IndexArea) []FoundSite {
	var out []FoundSite
	if a.AGS != "" {
		if n, ok := x.byAGS[a.AGS]; ok {
			for _, i := range x.towns[n].sites {
				if s := &x.Sites[i]; a.Allows(s.Family) {
					out = append(out, FoundSite{IndexSite: s, DistanceM: geo.MetresBetween(a.At, s.At)})
				}
			}
		}
		return out
	}
	for i := range x.Sites {
		s := &x.Sites[i]
		if m, ok := near(a.At, s.At, float64(a.RadiusM)); ok && a.Allows(s.Family) {
			out = append(out, FoundSite{IndexSite: s, DistanceM: m})
		}
	}
	return out
}

// StationsIn are the filling stations of the area a, nearest its point first.
func (x *Index) StationsIn(a IndexArea) []IndexStation {
	type found struct {
		s IndexStation
		m float64
	}
	var all []found
	n, town := x.byAGS[a.AGS]
	for _, s := range x.Stations {
		m, in := 0.0, town && s.town == n
		if a.AGS == "" {
			m, in = near(a.At, s.At, float64(a.RadiusM))
		} else if in {
			m = geo.MetresBetween(a.At, s.At)
		}
		if in && a.Allows(s.Family) {
			all = append(all, found{s, m})
		}
	}
	slices.SortFunc(all, func(a, b found) int { return cmp.Or(cmp.Compare(a.m, b.m), cmp.Compare(a.s.ID, b.s.ID)) })
	out := make([]IndexStation, len(all))
	for i, f := range all {
		out[i] = f.s
	}
	return out
}

// The orders of a charging answer.
const (
	SortDistance = "distance"
	SortPrice    = "price"
	SortPower    = "power"
)

// ChargingSorts are the orders of a charging answer.
var ChargingSorts = []string{SortDistance, SortPrice, SortPower}

// keeps is whether the filter f and the class (empty: any) keep the points p,
// as the point filter of the read by distance does.
func (p IndexPoints) keeps(minKw float64, f Filter, class PowerClass) bool {
	if minKw > 0 && p.Kw < minKw || f.MaxKw > 0 && (p.Kw <= 0 || p.Kw > f.MaxKw) {
		return false
	}
	if f.Connector != "" && p.plugs&(1<<slices.Index(Connectors, f.Connector)) == 0 {
		return false
	}
	for _, t := range f.Terms {
		if p.terms&(1<<slices.Index(Terms, t)) == 0 {
			return false
		}
	}
	return class == "" || p.class == place(PowerClasses, class)
}

// Find are the charging places of the area a with a point q keeps, in q's
// order: the nearest first; the highest power first; or the lowest compared
// price first, then those whose price is shown and not compared, then those
// without a price. At one place in the order the nearer comes first.
func (x *Index) Find(a IndexArea, q Query, now time.Time) []FoundSite {
	out := x.sitesIn(a)
	out = slices.DeleteFunc(out, func(s FoundSite) bool {
		if q.Filter.OperatorKey != "" && s.OperatorKey != q.Filter.OperatorKey {
			return true
		}
		return !slices.ContainsFunc(s.Points, func(p IndexPoints) bool { return p.keeps(q.MinKw, q.Filter, q.Class) })
	})
	for i := range out {
		s := &out[i]
		for _, p := range s.Points {
			if !p.keeps(q.MinKw, q.Filter, q.Class) {
				continue
			}
			s.Count += int(p.N)
			s.Kw = max(s.Kw, p.Kw)
			published, ranked := p.priceAt(x.Compare, now)
			s.Priced = s.Priced || published
			if ranked && (s.PerKwh == nil || p.perKwh < *s.PerKwh) {
				s.PerKwh = &p.perKwh
			}
		}
	}
	slices.SortFunc(out, func(a, b FoundSite) int {
		var by int
		switch q.Sort {
		case SortPower:
			by = cmp.Or(cmp.Compare(b.Kw, a.Kw), cmp.Compare(b.Count, a.Count))
		case SortPrice:
			by = cmp.Compare(a.priceTier(), b.priceTier())
			if by == 0 && a.PerKwh != nil {
				by = cmp.Compare(*a.PerKwh, *b.PerKwh)
			}
		}
		return cmp.Or(by, cmp.Compare(a.DistanceM, b.DistanceM), cmp.Compare(a.Records[0], b.Records[0]))
	})
	return out
}

// priceTier is where a site stands in an order by price: a compared price, one
// that is only shown, none.
func (s FoundSite) priceTier() int {
	switch {
	case s.PerKwh != nil:
		return 0
	case s.Priced:
		return 1
	}
	return 2
}

// AreaTotals are the charging places of an area, whatever the filters.
type AreaTotals struct {
	Sites, Points int
	// MaxPowerKw is nil when no point states a power.
	MaxPowerKw *float64
	// OpenAllDay counts the sites with a point stated open around the clock.
	OpenAllDay int
	// Families are the sources of the sites counted.
	Families []string
	Prices   []ClassPrices
}

// ClassPrices are the prices of the points of one class in an area.
type ClassPrices struct {
	Class PowerClass
	// Points are those of the class, Priced those that publish a price per kWh
	// and Ranked those whose price is compared.
	Points, Priced, Ranked int
	// Lowest is the lowest compared price; nil when none is.
	Lowest *Lowest
}

// Lowest is the lowest compared price of a class.
type Lowest struct {
	PerKwh   float64
	VATAdded bool
	PricedAt time.Time
	Family   string
}

// Totals are the totals of the area a.
func (x *Index) Totals(a IndexArea, now time.Time) AreaTotals {
	out := AreaTotals{Prices: make([]ClassPrices, len(PowerClasses))}
	for i, class := range PowerClasses {
		out.Prices[i].Class = class
	}
	open := uint8(1) << slices.Index(Terms, "open247")
	for _, s := range x.sitesIn(a) {
		out.Sites++
		out.Points += s.PointCount()
		if kw := s.MaxKw(); kw > 0 && (out.MaxPowerKw == nil || kw > *out.MaxPowerKw) {
			out.MaxPowerKw = &kw
		}
		if slices.ContainsFunc(s.Points, func(p IndexPoints) bool { return p.terms&open != 0 }) {
			out.OpenAllDay++
		}
		if !slices.Contains(out.Families, s.Family) {
			out.Families = append(out.Families, s.Family)
		}
		for _, p := range s.Points {
			if p.class == 0 {
				continue
			}
			of := &out.Prices[p.class-1]
			of.Points += int(p.N)
			published, ranked := p.priceAt(x.Compare, now)
			if published {
				of.Priced += int(p.N)
			}
			if !ranked {
				continue
			}
			of.Ranked += int(p.N)
			if l := of.Lowest; l == nil || p.perKwh < l.PerKwh || p.perKwh == l.PerKwh && p.priced > l.PricedAt.Unix() {
				of.Lowest = &Lowest{PerKwh: p.perKwh, VATAdded: p.added, PricedAt: time.Unix(p.priced, 0).UTC(), Family: s.Family}
			}
		}
	}
	slices.Sort(out.Families)
	return out
}

// Unplaced is whether an object the area's town cannot count lies near it: one
// whose address names no town that can be confirmed, so that it is in no town's
// count. sites asks it of the charging places, else of the filling stations.
func (x *Index) Unplaced(a IndexArea, sites bool) bool {
	if sites {
		return slices.ContainsFunc(x.Sites, func(s IndexSite) bool { return s.town == noTown && x.isNear(a, s.At, s.Family) })
	}
	return slices.ContainsFunc(x.Stations, func(s IndexStation) bool { return s.town == noTown && x.isNear(a, s.At, s.Family) })
}

func (x *Index) isNear(a IndexArea, at geo.Point, family string) bool {
	_, ok := near(a.At, at, SiteTownMaxM)
	return ok && a.Allows(family)
}

// TownCount is how many of one kind of object a town has, and their sources.
type TownCount struct {
	N        int
	Families []string
}

// add counts one of family.
func (c *TownCount) add(family string) {
	c.N++
	if !slices.Contains(c.Families, family) {
		c.Families = append(c.Families, family)
	}
}

// TownCounts are the charging places and filling stations of the town ags of
// the sources allowed.
func (x *Index) TownCounts(ags string, allows func(family string) bool) (sites, stations TownCount) {
	n, ok := x.byAGS[ags]
	if !ok {
		return sites, stations
	}
	for _, i := range x.towns[n].sites {
		if f := x.Sites[i].Family; allows(f) {
			sites.add(f)
		}
	}
	for _, i := range x.towns[n].stations {
		if f := x.Stations[i].Family; allows(f) {
			stations.add(f)
		}
	}
	return sites, stations
}

// Strong are the charging places of the sources allowed, in the list's order,
// with a point of at least minKw or with at least minPoints points; 0 asks
// nothing.
func (x *Index) Strong(minKw float64, minPoints int, allows func(family string) bool) []*IndexSite {
	var out []*IndexSite
	for i := range x.Sites {
		s := &x.Sites[i]
		if allows(s.Family) && (minKw > 0 && s.MaxKw() >= minKw || minPoints > 0 && s.PointCount() >= minPoints) {
			out = append(out, s)
		}
	}
	return out
}
