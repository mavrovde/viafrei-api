package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Pages is the port of the catalogue of reference records.
type Pages interface {
	// Catalogue returns one page of q.Kind's records of families at now.
	Catalogue(ctx context.Context, q catalogue.Query, families []string, now time.Time) (catalogue.Page, error)
	// RoadSituations returns the readings on the road page p of families
	// at at, limit + 1 at most, newest first.
	RoadSituations(ctx context.Context, p catalogue.RoadPage, families []string, at time.Time, limit int) ([]catalogue.RoadSituationRow, error)
	// RoadWorks returns the open city roadworks of families on the road page p
	// at at, the latest start first, each with the message of the families
	// messages that tells it too.
	RoadWorks(ctx context.Context, p catalogue.RoadPage, families, messages []string, at time.Time) ([]catalogue.RoadSituationRow, error)
	// RoadWorkCounts sums up the city roadworks of families on the road page
	// p, open or ended, by source and kind.
	RoadWorkCounts(ctx context.Context, p catalogue.RoadPage, families []string) ([]catalogue.RoadMessage, error)
	// RoadHeld tells whether the road of p exists, as far as the
	// location-code list, the stored messages of families and the city
	// roadworks of works know it, and whether that list is loaded, without
	// which it cannot be told.
	RoadHeld(ctx context.Context, p catalogue.RoadPage, families, works []string) (held, loaded bool, err error)
	// LastingRoads returns the road pages that hold something lasting, as
	// the families decide it for every key; catalogue.ErrNotComputed while
	// it is not known yet.
	LastingRoads(ctx context.Context, families []string) ([]catalogue.LastingRoad, error)
	// RoadFacts returns the lasting facts of the road page p of families,
	// false when no source holds the road.
	RoadFacts(ctx context.Context, p catalogue.RoadPage, families []string) (catalogue.RoadFacts, bool, error)
}

// pageScopes are the scope and register domain each kind is read under:
// the stations of the transit register, the place pages of the
// gazetteer, the charging and fuel pages of the energy families, the road
// pages of the roads families, the Land pages' instant of the road
// operator's and the stop pages around a station of the transit families
// (the station's register and the timetables of its stops).
var pageScopes = map[catalogue.Kind]access.Scope{
	catalogue.Stations: "transit",
	catalogue.Places:   "places",
	catalogue.Charging: "energy",
	catalogue.Roads:    "roads",
	catalogue.States:   "roads",
	catalogue.Exits:    "roads",
	catalogue.Fuel:     "energy",
	catalogue.Stops:    "transit",
}

// CataloguePage answers one page of a kind's records for key, from the
// families of the kind's domain it may read (the scope of the kind
// required), crediting the families whose records the page lists.
func (s *Service) CataloguePage(ctx context.Context, key access.Record, q catalogue.Query) (catalogue.Page, Answer[struct{}], error) {
	scope, ok := pageScopes[q.Kind]
	if !ok {
		return catalogue.Page{}, Answer[struct{}]{}, catalogue.ErrUnknownKind
	}
	if !key.Plan.Has(scope) {
		return catalogue.Page{}, Answer[struct{}]{}, ErrScopeDenied
	}
	answering := func(reg []access.Terms) []string { return access.Answering(reg, string(scope)) }
	q.PlacesLargest = 0
	if q.Kind == catalogue.Places && q.MinPopulation > 0 {
		// a floor lists the largest; a floor of 0 is the full catalogue
		q.PlacesLargest = s.set.PlacesLargest
	}
	if q.Kind == catalogue.Exits {
		answering = func(reg []access.Terms) []string { return exitFamilies(reg, key) }
	}
	if q.Kind == catalogue.Roads {
		reg, gate, err := s.gate(ctx, key)
		if err != nil {
			return catalogue.Page{}, Answer[struct{}]{}, err
		}
		if q.Lasting, err = s.lastingRoads(ctx, reg, gate); err != nil {
			return catalogue.Page{}, Answer[struct{}]{}, err
		}
		answering = func(reg []access.Terms) []string { return roadPageFamilies(reg, gate) }
	}
	var credit func([]string) []string
	if q.Kind == catalogue.Stations {
		// a station of the timetable's register is credited to the zHV
		// that keys it, as the site's station catalogue credits it
		credit = transit.StationRecordCredits
	}
	return listedCredited(ctx, s, key, answering, "", true, credit, func(permitted []string) (catalogue.Page, []string, error) {
		if q.Kind == catalogue.Charging && (q.MinKw > 0 || q.MinPoints > 0) {
			p, err := s.strongSites(ctx, q, permitted)
			return p, p.Families, err
		}
		p, err := s.repos.Pages.Catalogue(ctx, q, permitted, s.now())
		if err == nil && q.Kind == catalogue.Places {
			err = s.countEnergy(ctx, key, &p)
		}
		if credit != nil {
			for i := range p.Items {
				if f := p.Items[i].Family; f != nil {
					c := transit.StationRecordCredit(*f)
					p.Items[i].Family = &c
				}
			}
		}
		return p, p.Families, err
	})
}

// roadPageFamilies are the families the road pages are listed by: the roads
// families, and those of the lasting roads the key may read, to credit them;
// one of these it may not read takes no road from the list, so it does not
// make the page partial.
func roadPageFamilies(reg []access.Terms, gate access.Gate) []string {
	out := access.Answering(reg, "roads")
	for _, f := range lastingFamilies(reg, gate) {
		if gate.Permits(f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// exitFamilies are the families the exit pages are read from: the roads
// families (the road operator's closures and roadworks), the parking
// families when the key's plan has the scope parking (the facilities at a
// junction), and the location-code list that names the junctions.
func exitFamilies(reg []access.Terms, key access.Record) []string {
	out := access.Answering(reg, "roads")
	if key.Plan.Has("parking") {
		out = append(out, access.Answering(reg, "parking")...)
	}
	for _, t := range reg {
		if t.Family == catalogue.ExitRegisterFamily && !slices.Contains(out, t.Family) {
			out = append(out, t.Family)
		}
	}
	return out
}
