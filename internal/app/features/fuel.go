package features

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// Fuel is the filling-station port.
type Fuel interface {
	// FuelNear returns the filling stations of the given families within
	// q's radius, nearest first, at most fuel.near_max, each with its newest
	// price per grade.
	FuelNear(ctx context.Context, q energy.FuelQuery, families []string) ([]energy.FuelStation, error)
	OSMFuelNear(ctx context.Context, q energy.FuelQuery, families []string, limit int) ([]energy.OSMFuelStation, error)
	// FuelSlugs returns the page slug of each filling station of ids that
	// has one, by id.
	FuelSlugs(ctx context.Context, ids []string) (map[string]string, error)
	// FuelStation returns the filling station with this id of the given
	// families, with its newest price per grade reported in the held window
	// up to now, or energy.ErrNotFound.
	FuelStation(ctx context.Context, id string, families []string, now time.Time, held time.Duration) (energy.FuelStationPage, error)
	// FuelStationOfSlug is the id of the filling station a page slug
	// names; "" when it names none.
	FuelStationOfSlug(ctx context.Context, slug string) (string, error)
	// FormerFuelStation is what a fuel page slug named before, or still
	// names, as far as one of the given families holds it: whether it ended
	// and the station's present slug, no datum of the station.
	FormerFuelStation(ctx context.Context, slug string, families []string) (energy.Former, error)
	// WithdrawnFuelStation returns the last facts of the withdrawn filling
	// station with this id of the given families and when it was last
	// reported, with no price, opening state or hours; energy.ErrNotFound
	// when there is none, or its source lists it.
	WithdrawnFuelStation(ctx context.Context, id string, families []string) (energy.FuelStationPage, error)
	// FuelCoverage reads what the given families hold around q's position
	// (energy.FuelCoverage), its fresh window ending at now.
	FuelCoverage(ctx context.Context, q energy.FuelQuery, families []string, now time.Time) (energy.FuelCoverage, error)
}

// FuelStations is a fuel answer and what its open filter left out.
type FuelStations struct {
	Answer[energy.FuelStation]
	Matched        int
	DroppedClosed  int
	DroppedUnknown int
	// DroppedNotWholeDay counts the stations whole_day left out; OpenAt is
	// the instant open_at named.
	DroppedNotWholeDay int
	OpenAt             *time.Time
	// Coverage is the coverage read, where the query asked for it
	// (energy.FuelQuery.Coverage); nil else.
	Coverage *energy.FuelCoverage
	// Town is the town asked for by its key; nil for a circle.
	Town *FuelTownAnswer
	// OSMWithoutPrice are the OpenStreetMap stations with no held station
	// hold, where the key may read OpenStreetMap's places.
	OSMWithoutPrice []energy.OSMFuelStation
}

// fuelAnswering are the families a fuel answer is asked of: the energy
// families that hold filling stations. A key that may read none of them is
// refused (access.ErrNonePermitted, 403 source-not-permitted), never
// answered empty: the steward's ruling of 2026-12-01 (api#345).
func (s *Service) fuelAnswering(ctx context.Context, reg []access.Terms) ([]string, error) {
	return s.consultedIn(ctx, provenance.DatasetFuel, access.Answering(reg, "energy"))
}

// FuelStations answers "where can I fill up near here" for key (FR-ENERGY),
// ranked as energy.RankFuel ranks.
func (s *Service) FuelStations(ctx context.Context, key access.Record, q energy.FuelQuery) (FuelStations, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return FuelStations{}, err
	}
	answering, err := s.fuelAnswering(ctx, reg)
	if err != nil {
		return FuelStations{}, err
	}
	permitted, partial, err := gate.Answer(answering)
	if err != nil {
		return FuelStations{}, err
	}
	var (
		near []energy.FuelStation
		town *FuelTownAnswer
	)
	if q.AGS != "" {
		near, town, err = s.fuelInTown(ctx, gate, &q, permitted)
	} else {
		near, err = s.repos.Fuel.FuelNear(ctx, q, permitted)
	}
	if err != nil {
		return FuelStations{}, err
	}
	now := s.now()
	a := energy.RankFuel(near, q, now)
	// The page slugs of the stations kept, as the platform's fuel card links
	// each to its page; read for them alone, not for every station ranked.
	if len(a.Stations) > 0 {
		ids := make([]string, len(a.Stations))
		for i, st := range a.Stations {
			ids[i] = st.ID
		}
		slugs, err := s.repos.Fuel.FuelSlugs(ctx, ids)
		if err != nil {
			return FuelStations{}, err
		}
		for i, st := range a.Stations {
			if v, ok := slugs[st.ID]; ok {
				a.Stations[i].Slug = &v
			}
		}
	}
	var cover *energy.FuelCoverage
	switch {
	case town != nil && town.Stations > 0:
		c := energy.CoverageOf(near, q, now)
		c.StationsInRadius = town.Stations
		cover = &c
	case q.Coverage && (q.Sort == "price" || len(a.Stations) == 0):
		c, err := s.repos.Fuel.FuelCoverage(ctx, q, permitted, now)
		if err != nil {
			return FuelStations{}, err
		}
		cover = &c
	}
	var contributed []string
	for _, st := range a.Stations {
		contributed = append(contributed, st.Family)
	}
	// The OpenStreetMap stations without a price, as today's list adds them,
	// at most the answer's limit and five, of the places families the key
	// may read; none when it may read none.
	var osm []energy.OSMFuelStation
	if places, _, err := gate.Answer(access.Answering(reg, "places")); err == nil && town == nil {
		if osm, err = s.repos.Fuel.OSMFuelNear(ctx, q, places, min(q.Limit, energy.MaxOSMFuel)); err != nil {
			return FuelStations{}, err
		}
	}
	for _, o := range osm {
		contributed = append(contributed, o.Family)
	}
	if err := gate.Check(contributed); err != nil {
		return FuelStations{}, err
	}
	// An empty answer credits the families of filling stations it was
	// asked of (fuelAnswering), not every energy family (charging,
	// hydrogen), as the platform's fuel search credits its own sources.
	fams, err := s.provenanceOf(ctx, contributed, permitted)
	if err == nil && town != nil {
		fams, err = s.withCredits(ctx, fams, append(slices.Clone(town.Families), places.KreisFamily))
	}
	if err != nil {
		return FuelStations{}, err
	}
	return FuelStations{
		Answer:  Answer[energy.FuelStation]{Items: a.Stations, HasMore: a.Matched > len(a.Stations), Families: fams, Partial: partial, At: now},
		Matched: a.Matched, DroppedClosed: a.DroppedClosed, DroppedUnknown: a.DroppedUnknown,
		DroppedNotWholeDay: a.DroppedNotWholeDay, OpenAt: a.OpenAt, Coverage: cover, OSMWithoutPrice: osm, Town: town,
	}, nil
}

// FuelStation answers one filling station by its id for key (the site's
// station page and its price block), with its page slug. An id no station
// carries that is a page slug answers the station the slug names
// (FuelStationOfSlug), with its current slug. A slug its page had before
// answers the present slug alone, with no ID and no datum of the station
// (formerFuel). A family the key may not read makes it not found, never a
// partial answer.
func (s *Service) FuelStation(ctx context.Context, key access.Record, id string, held time.Duration) (energy.FuelStationPage, Answer[struct{}], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return energy.FuelStationPage{}, Answer[struct{}]{}, err
	}
	answering, err := s.fuelAnswering(ctx, reg)
	if err != nil {
		return energy.FuelStationPage{}, Answer[struct{}]{}, err
	}
	permitted, _, err := gate.Answer(answering)
	if err != nil {
		return energy.FuelStationPage{}, Answer[struct{}]{}, err
	}
	now := s.now()
	st, err := s.repos.Fuel.FuelStation(ctx, id, permitted, now, held)
	bySlug := errors.Is(err, energy.ErrNotFound) && energy.IsPageSlug(id)
	if bySlug {
		var owner string
		if owner, err = s.repos.Fuel.FuelStationOfSlug(ctx, id); err == nil {
			err = energy.ErrNotFound
			if owner != "" {
				st, err = s.repos.Fuel.FuelStation(ctx, owner, permitted, now, held)
			}
		}
	}
	if err == nil {
		var slugs map[string]string
		if slugs, err = s.repos.Fuel.FuelSlugs(ctx, []string{st.ID}); err != nil {
			return energy.FuelStationPage{}, Answer[struct{}]{}, err
		}
		if v, ok := slugs[st.ID]; ok {
			st.Slug = &v
		}
	}
	if bySlug && (errors.Is(err, energy.ErrNotFound) || err == nil && (st.Slug == nil || *st.Slug != id)) {
		st, err = s.formerFuel(ctx, id, permitted, now, st, err)
	}
	if err != nil {
		return energy.FuelStationPage{}, Answer[struct{}]{}, err
	}
	if err := gate.Check([]string{st.Family}); err != nil {
		return energy.FuelStationPage{}, Answer[struct{}]{}, err
	}
	fams, err := s.attributed(ctx, []string{st.Family})
	if err != nil {
		return energy.FuelStationPage{}, Answer[struct{}]{}, err
	}
	return st, Answer[struct{}]{Families: fams, At: now}, nil
}

// formerFuel is what the fuel page slug answers that is no present address:
// the present slug alone when it was one (data-steward ruling 2026-12-28),
// else why its page has ended (ended), or energy.ErrNotFound when its station
// has no page now. A slug that never was an address stays what it was
// answered as: st, notFound.
//
// While a withdrawn station is in the wait (Settings.GoneAfter) its address
// answers its last facts and when it was last reported, with no price, opening
// state or hours (ruling 2026-12-28, F3, F4, F6).
func (s *Service) formerFuel(ctx context.Context, slug string, families []string, now time.Time, st energy.FuelStationPage, notFound error) (energy.FuelStationPage, error) {
	past, err := s.repos.Fuel.FormerFuelStation(ctx, slug, families)
	switch {
	case err != nil:
		return energy.FuelStationPage{}, err
	case past.ID == "":
		return st, notFound
	case past.Family == "":
		return energy.FuelStationPage{}, ErrUnsure // its row is missing: a station is withdrawn, never deleted
	case past.ClosedAt != nil && !s.inWait(*past.ClosedAt, now):
		return energy.FuelStationPage{}, s.ended(ctx, past.Family, closing{onDemand: true}, *past.ClosedAt, now, energy.ErrGone)
	case past.LastSlug != nil && *past.LastSlug != slug:
		return energy.FuelStationPage{FuelStation: energy.FuelStation{Family: past.Family, Slug: past.LastSlug}}, nil
	case past.ClosedAt == nil:
		return energy.FuelStationPage{}, energy.ErrNotFound
	}
	last, err := s.repos.Fuel.WithdrawnFuelStation(ctx, past.ID, families)
	if errors.Is(err, energy.ErrNotFound) {
		return energy.FuelStationPage{}, ErrUnsure // listed again since: the next read answers it
	}
	if err != nil {
		return energy.FuelStationPage{}, err
	}
	last.Slug = &slug
	return last, nil
}

// ChargingSite answers one charging site by its id for key, with its points
// and their last reported availability (the site's own page). An id
// without a colon is a page slug: it answers the site its place's page
// stands for (ChargingSiteOfSlug), whose slug the answer carries. A slug no
// site carries now is looked up among the retired ones (FormerChargingSite):
// its site is answered with its present slug. A slug whose site its source
// lists no more answers the site's last facts while it is in the wait
// (Settings.GoneAfter, Site.LastReported), then energy.ErrGone, or ErrUnsure
// while its source is not up to date (ended). A slug of a site whose source
// answers no more (SiteSource.AnswersUntil) is energy.ErrGone, open or closed
// and whether the key may still read the source or not. Else a family the key
// may not read makes it not found, never a partial answer.
func (s *Service) ChargingSite(ctx context.Context, key access.Record, id string, statusMaxAge time.Duration) (Answer[energy.Site], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	var past energy.Former
	slug, q := "", energy.Query{SiteID: id, Access: energy.FilterAll, Limit: 1, Filter: energy.Filter{StatusMaxAge: statusMaxAge}, PageSlugs: key.Plan.Has(access.ScopeSite)}
	if !strings.Contains(id, ":") {
		slug, q.ClosedSince = id, s.now().Add(-s.set.GoneAfter)
		if q.SiteID, err = s.repos.Charging.ChargingSiteOfSlug(ctx, slug); err != nil {
			return Answer[energy.Site]{}, err
		}
		if q.SiteID == "" {
			if past, err = s.formerSite(ctx, reg, gate, slug); err != nil {
				return Answer[energy.Site]{}, err
			}
			if q.SiteID = past.ID; q.SiteID == "" {
				return Answer[energy.Site]{}, s.noSite(ctx, past, s.now())
			}
		}
	}
	a, err := s.charging(ctx, reg, gate, q)
	if err != nil {
		return Answer[energy.Site]{}, err
	}
	if len(a.Items) == 0 {
		if slug != "" && past.Family == "" { // a present address of a closed site
			if past, err = s.formerSite(ctx, reg, gate, slug); err != nil {
				return Answer[energy.Site]{}, err
			}
		}
		return Answer[energy.Site]{}, s.noSite(ctx, past, s.now())
	}
	if slug != "" {
		over, err := s.sourceEnded(ctx, a.Items[0].Family, s.now())
		if err != nil {
			return Answer[energy.Site]{}, err
		}
		if over {
			return Answer[energy.Site]{}, energy.ErrGone
		}
	}
	switch site := &a.Items[0]; {
	case site.LastReported != nil:
		// Its last facts: where and what, never whether a point is free now.
		for i := range site.Points {
			site.Points[i].Availability = nil
		}
		if q.PageSlugs && site.Slug == nil {
			site.Slug = past.LastSlug
		}
	case past.ID != "" && q.PageSlugs && site.Slug == nil:
		// a former address of a site with no page
		return Answer[energy.Site]{}, energy.ErrNotFound
	}
	a.HasMore, a.Partial = false, false
	return a, nil
}

// ChargingSitePlaces is what site's own page names beside it, for key: the
// Gemeinde its address's town names (energy.TownOf) when the key may read
// the BKG gazetteer, and its nearest named motorway junction when it may
// read the location code list; fams, the answer's families, with each
// family a named place came from credited. A family the key may not read
// leaves its place nil, never refused.
func (s *Service) ChargingSitePlaces(ctx context.Context, key access.Record, site energy.Site, fams []provenance.Family) (energy.SiteContext, []provenance.Family, error) {
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return energy.SiteContext{}, nil, err
	}
	var towns, exits []string
	if gate.Permits(places.KreisFamily) {
		towns = []string{places.KreisFamily}
	}
	if gate.Permits(CorridorFamily) {
		exits = []string{CorridorFamily}
	}
	if towns == nil && exits == nil {
		return energy.SiteContext{}, fams, nil
	}
	cands, exit, err := s.repos.Charging.ChargingSiteContext(ctx, site.Location, towns, exits)
	if err != nil {
		return energy.SiteContext{}, nil, err
	}
	out := energy.SiteContext{Town: energy.TownOf(site.Address.City, cands), Exit: exit}
	var credited []string
	if out.Town != nil {
		credited = append(credited, places.KreisFamily)
	}
	if out.Exit != nil {
		credited = append(credited, CorridorFamily)
	}
	if fams, err = s.withCredits(ctx, fams, credited); err != nil {
		return energy.SiteContext{}, nil, err
	}
	return out, fams, nil
}
