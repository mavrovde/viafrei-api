package features

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// ErrCommercialUse refuses an order of charging prices to a key of commercial
// use: the terms of some of the sources compared let them be shown to
// consumers and never sold.
var ErrCommercialUse = errors.New("features: charging prices are compared for consumer answers alone")

// EnergyIndex is the port of the index of every charging place and filling
// station with its town, and of the reads of those chosen from it.
type EnergyIndex interface {
	// EnergyIndex returns the index and when it was read, or
	// energy.ErrIndexNotComputed. It holds the rows of every source.
	EnergyIndex(ctx context.Context) (*energy.Index, time.Time, error)
	// IndexFamilies returns those of families whose rows of the index the key
	// of ctx may be answered from.
	IndexFamilies(ctx context.Context, families []string) ([]string, error)
	// ChargingOf returns the charging sites ids of the given families, each with
	// the points q's filters keep, and the earliest availability report of them
	// dated after now, as ChargingNear does; one closed since is left out.
	ChargingOf(ctx context.Context, ids []string, q energy.Query, families []string, now time.Time) ([]energy.Site, *time.Time, error)
	// FuelOf returns the filling stations ids of the given families, nearest q's
	// position first, as FuelNear does.
	FuelOf(ctx context.Context, ids []string, q energy.FuelQuery, families []string) ([]energy.FuelStation, error)
}

// EnergyTown is the town a charging or fuel answer is about.
type EnergyTown struct {
	AGS, Name string
	At        geo.Point
	// Unplaced is set when an object near the town is in no town's count,
	// because its address names no town that can be confirmed.
	Unplaced bool
}

// ChargingArea is what a charging answer from the index says of the whole town
// or circle, whatever its filters.
type ChargingArea struct {
	// Town is nil for a circle.
	Town *EnergyTown
	energy.AreaTotals
	// Compared is what the prices are compared by.
	Compared energy.Comparison
	// Found is how many places the filters keep.
	Found int
}

// indexArea is the index, and the part of it a question about the town ags, or
// about radiusM metres around at when ags is empty, is answered from: of the
// permitted families whose rows the key may be given.
func (s *Service) indexArea(ctx context.Context, gate access.Gate, ags string, at geo.Point, radiusM int, permitted []string) (*energy.Index, energy.IndexArea, *EnergyTown, error) {
	x, _, err := s.repos.EnergyIndex.EnergyIndex(ctx)
	if err != nil {
		return nil, energy.IndexArea{}, nil, err
	}
	area := energy.IndexArea{AGS: ags, At: at, RadiusM: radiusM}
	if area.Allows, err = s.indexAllows(ctx, permitted); err != nil || ags == "" {
		return x, area, nil, err
	}
	if !gate.Permits(places.KreisFamily) {
		return nil, energy.IndexArea{}, nil, access.ErrNonePermitted
	}
	t, err := x.Town(ags)
	if err != nil {
		return nil, energy.IndexArea{}, nil, err
	}
	area.At = t.At
	return x, area, &EnergyTown{AGS: t.AGS, Name: t.Name, At: t.At}, nil
}

// indexAllows is whether a family's rows of the index may be answered, of those
// permitted.
func (s *Service) indexAllows(ctx context.Context, permitted []string) (func(string) bool, error) {
	fams, err := s.repos.EnergyIndex.IndexFamilies(ctx, permitted)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(fams))
	for _, f := range fams {
		allowed[f] = true
	}
	return func(f string) bool { return allowed[f] }, nil
}

// chargingIndexed answers a charging question from the index
// (energy.Query.Indexed): the places are chosen, ordered and cut in it, and
// those answered are read whole, one item a place.
func (s *Service) chargingIndexed(ctx context.Context, key access.Record, reg []access.Terms, gate access.Gate, permitted []string, partial bool, q energy.Query) (Answer[energy.Site], error) {
	sold := key.Plan.UseClass == access.UseCommercial
	if sold && q.Sort == energy.SortPrice {
		return Answer[energy.Site]{}, ErrCommercialUse
	}
	x, area, town, err := s.indexArea(ctx, gate, q.AGS, q.At, q.RadiusM, permitted)
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	now := s.now()
	q.At = area.At
	found := x.Find(area, q, now)
	from, to := q.Offset, q.Offset+q.Limit
	switch {
	case q.Filter.OnlyAvailable:
		// The first of the order are examined and the free ones kept, as in a
		// circle.
		from, to = 0, energy.OnlyAvailableScan
	case q.Sort == energy.SortPrice:
		// Whole blocks, in each of which the places with no free point yield.
		b := max(s.set.PriceBlock, 1)
		from, to = from/b*b, (to+b-1)/b*b
	}
	from = min(from, len(found))
	sites, next, err := s.foundSites(ctx, x, found[from:min(to, len(found))], q, permitted, now)
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	if err := s.endedSources(ctx, sites, now, energy.MarkEnded); err != nil {
		return Answer[energy.Site]{}, err
	}
	contributed := siteFamilies(sites)
	if err := gate.Check(contributed); err != nil {
		return Answer[energy.Site]{}, err
	}
	fams, err := s.creditsOf(ctx, contributed)
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	out := Answer[energy.Site]{Items: sites, HasMore: len(found) > q.Offset+q.Limit, Families: fams, Partial: partial, At: now, NextReport: next}
	switch {
	case q.Filter.OnlyAvailable:
		onlyAvailable(&out, q)
	case q.Sort == energy.SortPrice:
		energy.FreeFirst(out.Items, max(s.set.PriceBlock, 1), now, StatusLimits(q.Filter.StatusMaxAge, out.Families))
		out.Items = out.Items[min(q.Offset-from, len(out.Items)):min(q.Offset-from+q.Limit, len(out.Items))]
		creditOnly(&out)
	}
	if err := s.chargingBeside(ctx, reg, gate, &out, q); err != nil {
		return Answer[energy.Site]{}, err
	}
	out.Area = &ChargingArea{Town: town, AreaTotals: x.Totals(area, now), Compared: x.Compare, Found: len(found)}
	out.InRadiusAll = out.Area.Sites
	if len(out.Items) == 0 {
		out.InRadius = &out.Area.Sites
	}
	if sold {
		out.Area.Prices = nil
	}
	// What the totals count is credited too, and the register a town is named by.
	credits := out.Area.Families
	if town != nil {
		town.Unplaced = x.Unplaced(area, true)
		credits = append(slices.Clone(credits), places.KreisFamily)
	}
	out.Families, err = s.withCredits(ctx, out.Families, credits)
	return out, err
}

// foundSites reads the places found whole, in their order: each one item, its
// page's record with the points of all its records that q keeps. A place that
// has none left since the index was read is left out.
func (s *Service) foundSites(ctx context.Context, x *energy.Index, found []energy.FoundSite, q energy.Query, permitted []string, now time.Time) ([]energy.Site, *time.Time, error) {
	if len(found) == 0 {
		return []energy.Site{}, nil, nil
	}
	var ids []string
	for _, f := range found {
		ids = append(ids, f.Records...)
	}
	slugs := q.PageSlugs
	q.PageSlugs = false // the index holds them
	read, next, err := s.repos.EnergyIndex.ChargingOf(ctx, ids, q, permitted, now)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]energy.Site, len(read))
	for _, v := range read {
		byID[v.ID] = v
	}
	out := make([]energy.Site, 0, len(found))
	for _, f := range found {
		site, ok := byID[f.Records[0]]
		if !ok {
			continue
		}
		for _, id := range f.Records[1:] {
			site.Points = append(site.Points, byID[id].Points...)
		}
		site.KeepClass(q.Class)
		if len(site.Points) == 0 {
			continue
		}
		if q.Sort == energy.SortPrice {
			site.RankPrices(x.Compare, now)
		}
		if slugs {
			site.Slug = &f.Slug
		}
		out = append(out, site)
	}
	return out, next, nil
}

// creditOnly leaves the credits of the sites the answer still lists.
func creditOnly(a *Answer[energy.Site]) {
	credited := siteFamilies(a.Items)
	a.Families = slices.DeleteFunc(a.Families, func(f provenance.Family) bool { return !slices.Contains(credited, f.Source.Family) })
}

// fuelInTown reads the filling stations of the town q asks, at most
// fuel.town_max, with q placed at the town's point.
func (s *Service) fuelInTown(ctx context.Context, gate access.Gate, q *energy.FuelQuery, permitted []string) ([]energy.FuelStation, *FuelTownAnswer, error) {
	x, area, town, err := s.indexArea(ctx, gate, q.AGS, q.At, 0, permitted)
	if err != nil {
		return nil, nil, err
	}
	q.At, q.RadiusM = area.At, 0
	all := x.StationsIn(area)
	town.Unplaced = x.Unplaced(area, false)
	out := &FuelTownAnswer{EnergyTown: *town, Stations: len(all)}
	if len(all) == 0 {
		return nil, out, nil
	}
	for _, st := range all {
		if !slices.Contains(out.Families, st.Family) {
			out.Families = append(out.Families, st.Family)
		}
	}
	slices.Sort(out.Families)
	ids := make([]string, 0, len(all))
	for _, st := range all[:min(len(all), max(s.set.FuelTownMax, 1))] {
		ids = append(ids, st.ID)
	}
	near, err := s.repos.EnergyIndex.FuelOf(ctx, ids, *q, permitted)
	return near, out, err
}

// FuelTownAnswer is the town a fuel answer is about and how many of the
// filling stations held are in it.
type FuelTownAnswer struct {
	EnergyTown
	Stations int
	// Families are their sources.
	Families []string
}

// strongSites is the page of the charging places q's floors keep.
func (s *Service) strongSites(ctx context.Context, q catalogue.Query, permitted []string) (catalogue.Page, error) {
	x, _, err := s.repos.EnergyIndex.EnergyIndex(ctx)
	if err != nil {
		return catalogue.Page{}, err
	}
	allows, err := s.indexAllows(ctx, permitted)
	if err != nil {
		return catalogue.Page{}, err
	}
	all := x.Strong(q.MinKw, q.MinPoints, allows)
	from := min(q.Offset, len(all))
	to := min(from+q.Limit, len(all))
	p := catalogue.Page{Total: len(all), Items: []catalogue.Entry{}, HasMore: to < len(all)}
	for _, v := range all[from:to] {
		e := catalogue.Entry{Slug: v.Slug}
		if !v.Day.IsZero() {
			e.LastModified = &v.Day
		}
		p.Items = append(p.Items, e)
		if !slices.Contains(p.Families, v.Family) {
			p.Families = append(p.Families, v.Family)
		}
	}
	return p, nil
}

// countEnergy states for each Gemeinde of the page p how many charging places
// and filling stations are in it, for a key that may read energy, and adds the
// sources counted to the page's. While the index is not computed the counts stay
// unknown.
func (s *Service) countEnergy(ctx context.Context, key access.Record, p *catalogue.Page) error {
	if !key.Plan.Has("energy") || s.repos.EnergyIndex == nil {
		return nil
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return err
	}
	permitted, _, err := gate.Answer(access.Answering(reg, "energy"))
	if err != nil {
		return nil //nolint:nilerr // the key may read none of them: its places are listed without the counts
	}
	x, _, err := s.repos.EnergyIndex.EnergyIndex(ctx)
	if errors.Is(err, energy.ErrIndexNotComputed) {
		return nil
	}
	if err != nil {
		return err
	}
	allows, err := s.indexAllows(ctx, permitted)
	if err != nil {
		return err
	}
	for i := range p.Items {
		e := &p.Items[i]
		if e.Municipality == nil {
			continue
		}
		sites, stations := x.TownCounts(*e.Municipality, allows)
		e.ChargingSites, e.FuelStations = &sites.N, &stations.N
		for _, f := range slices.Concat(sites.Families, stations.Families) {
			if !slices.Contains(p.Families, f) {
				p.Families = append(p.Families, f)
			}
		}
	}
	return nil
}
