package features

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Now is the port of Germany now's reads.
type Now interface {
	// NowPunctuality reads every area's punctuality of the families.
	NowPunctuality(ctx context.Context, families []string) ([]now.AreaRow, error)
	// NowStations reads the main stations' half hour up to at, each named
	// by the register's rows of the families.
	NowStations(ctx context.Context, families []string, at time.Time) ([]now.StationRow, error)
	// NowReports reads the road reports in force at at of the families.
	NowReports(ctx context.Context, families []string, at time.Time) ([]now.ReportRow, error)
	// NowReportPlaces looks up the nearest named junction of each located
	// event's road, in the events' order.
	NowReportPlaces(ctx context.Context, events []now.Event) ([]now.NearRow, error)
	// NowJunctions reads the named junctions of the motorways, as the
	// location-code list of the families gives them.
	NowJunctions(ctx context.Context, roads, families []string) ([]now.Junction, error)
	// NowJamsPolice reads the police sources' jam messages around the
	// ten cities at at.
	NowJamsPolice(ctx context.Context, families, places []string, at time.Time) ([]now.PoliceJamRow, error)
	// NowJamsMotorway reads the road operator's jam warnings around the
	// ten cities at at.
	NowJamsMotorway(ctx context.Context, families []string, at time.Time) ([]now.MotorwayJamRow, error)
}

// The families the transit tiles credit beside the realtime reports: the
// static timetable (the stations' stops, the untimed rule) and the
// gazetteer (a city's name).
const (
	timetableFamily = "delfi_static"
	gazetteerFamily = "bkg_gvisys"
)

// NowTile is one topic's tile.
type NowTile struct {
	Topic       now.Topic
	Outcome     now.Outcome
	Cadence     time.Duration
	Seen        now.Seen
	Sources     []string
	Missing     []string
	Punctuality *now.PunctualityFigures
	Stations    *now.StationFigures
	Reports     *now.ReportsFigures
	Jams        *now.JamsFigures
}

// NowAnswer is Germany now: the asked topics' tiles, in the topics' order,
// and the families the tiles credit.
type NowAnswer struct {
	Tiles []NowTile
	Meta  Answer[struct{}]
}

// Now answers the topics for key, a key of the site's scope: each tile
// read on its own, at the same time, from the families the key may read;
// a tile whose read fails or is withheld says so and the others answer.
//
// The tiles' reads and their provenance may come from kept reads, read
// again off the request path (the store's keeper), as the platform's
// digest answers the home from its last round: the answer is then as of
// its oldest read.
func (s *Service) Now(ctx context.Context, key access.Record, topics []now.Topic) (NowAnswer, error) {
	if !key.Plan.Has(access.ScopeSite) {
		return NowAnswer{}, ErrScopeDenied
	}
	ctx = provenance.WithKept(ctx)
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return NowAnswer{}, err
	}
	held := map[string]bool{}
	for _, t := range reg {
		held[t.Family] = true
	}
	// split is the asked families the key may read, and whether there are
	// others. Those are never named: a tile's Missing are sources the key
	// may read that did not answer.
	split := func(asked ...string) (permitted []string, withheld bool) {
		for _, f := range asked {
			if held[f] && gate.Permits(f) {
				permitted = append(permitted, f)
			} else {
				withheld = true
			}
		}
		return permitted, withheld
	}
	stale := s.set.NowStale
	stationFamilies, _ := split(access.Answering(reg, "transit")...)
	tiles := make([]NowTile, len(topics))
	var wg sync.WaitGroup
	parts := partPanics{log: s.log, answer: "now"}
	// asked are, by tile, the families its read asks.
	asked, partial := make([][]string, len(topics)), false
	for i, topic := range topics {
		tiles[i] = NowTile{Topic: topic, Cadence: s.set.NowCadence, Seen: now.Seen{StaleAfter: stale}, Sources: []string{}, Missing: []string{}}
		t := &tiles[i]
		if topic == now.Reports {
			permitted, withheld := split(append(slices.Clone(now.ReportFamilies()), catalogue.ExitRegisterFamily)...)
			asked[i], partial, t.Seen.StaleAfter = permitted, partial || withheld, now.ReportsStaleS*time.Second
			// A roads source that nothing says the reports read or not, as
			// after a start with the sources' values lost; the location-code
			// list is asked by its name and is none.
			unknown, _ := split(access.Answering(reg, "roads")...)
			unknown = slices.DeleteFunc(unknown, func(f string) bool { return slices.Contains(permitted, f) })
			t.Missing = append(t.Missing, missingOf(answers.ReadNational, unknown)...)
			if slices.Equal(permitted, []string{catalogue.ExitRegisterFamily}) || len(permitted) == 0 {
				t.Outcome = now.OutcomeWithheld
				continue
			}
			parts.do(&wg, string(topic), func() {
				ctx, cancel := s.partContext(ctx)
				defer cancel()
				s.nowReports(ctx, t, permitted)
			})
			continue
		}
		if topic == now.Jams {
			permitted, withheld := split(append(slices.Clone(now.JamPoliceFamilies()), now.JamMotorwayFamily, now.JamPlacesFamily)...)
			asked[i], partial, t.Seen.StaleAfter = permitted, partial || withheld, now.JamsStaleS*time.Second
			if !slices.Contains(permitted, now.NationwideJamFamily()) || !slices.Contains(permitted, now.JamPlacesFamily) {
				t.Outcome = now.OutcomeWithheld
				continue
			}
			parts.do(&wg, string(topic), func() {
				ctx, cancel := s.partContext(ctx)
				defer cancel()
				s.nowJams(ctx, t, permitted)
			})
			continue
		}
		permitted, withheld := split(transit.TripUpdatesFamily, timetableFamily, gazetteerFamily)
		if topic == now.Station {
			permitted, withheld = split(transit.TripUpdatesFamily, timetableFamily)
		}
		asked[i], partial = permitted, partial || withheld
		if !slices.Contains(permitted, transit.TripUpdatesFamily) {
			t.Outcome = now.OutcomeWithheld
			continue
		}
		parts.do(&wg, string(topic), func() {
			ctx, cancel := s.partContext(ctx)
			defer cancel()
			switch topic {
			case now.Punctuality:
				rows, err := s.repos.Now.NowPunctuality(ctx, []string{transit.TripUpdatesFamily})
				if t.Outcome = s.readOutcome(err); err != nil {
					return
				}
				p, seen := now.BuildPunctuality(rows, stale)
				if !slices.Contains(permitted, gazetteerFamily) {
					p.Cities = []now.Area{}
				}
				t.Seen, t.Punctuality = seen, &p
				if len(rows) == 0 {
					t.Outcome = now.OutcomeEmpty
					return
				}
				t.Sources = creditedOf(permitted, len(p.Cities) > 0)
			case now.Station:
				rows, err := s.repos.Now.NowStations(ctx, stationFamilies, s.now())
				if t.Outcome = s.readOutcome(err); err != nil {
					return
				}
				st, seen := now.BuildStations(rows, stale)
				t.Seen, t.Stations = seen, &st
				if st.Reporting == 0 {
					t.Outcome = now.OutcomeEmpty
					return
				}
				t.Sources = append(creditedOf(permitted, false), slugFamilies(rows, stationFamilies)...)
			}
		})
	}
	wg.Wait()
	parts.raise()
	var credited []string
	unanswered := false
	for i := range tiles {
		t := &tiles[i]
		if t.Outcome == now.OutcomeTimeout || t.Outcome == now.OutcomeUnavailable {
			t.Missing = asked[i]
		}
		credited = append(credited, t.Sources...)
		unanswered = unanswered || len(t.Missing) > 0
	}
	fams, err := s.creditsOf(ctx, credited)
	if err != nil {
		return NowAnswer{}, err
	}
	s.translateTexts(ctx, fams, nowTexts(tiles))
	at := oldestRead(s.now(), provenance.KeptReadAt(ctx))
	return NowAnswer{Tiles: tiles, Meta: Answer[struct{}]{Families: fams, Partial: partial, Unanswered: unanswered, At: at}}, nil
}

// partContext is ctx bounded by the part deadline, when one is set.
func (s *Service) partContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if s.set.PartDeadline > 0 {
		return context.WithTimeout(ctx, s.set.PartDeadline)
	}
	return ctx, func() {}
}

// nowReports answers the reports tile from the permitted families: the
// reports in force ranked, the nearest named junction looked up for the
// located ones (a failed lookup costs the names, not the tile), and the
// exit page of each junction a report names when the location-code list
// is permitted.
func (s *Service) nowReports(ctx context.Context, t *NowTile, permitted []string) {
	families := slices.DeleteFunc(slices.Clone(permitted), func(f string) bool { return f == catalogue.ExitRegisterFamily })
	rows, err := s.repos.Now.NowReports(ctx, families, s.now())
	if t.Outcome = s.readOutcome(err); err != nil {
		return
	}
	top := now.TopReports(rows)
	s.reportsWithoutCodes(top)
	var asked []now.Event
	for _, e := range top {
		if e.Located() {
			asked = append(asked, e)
		}
	}
	near := now.PlacesNear{Read: true}
	if len(asked) > 0 {
		if found, err := s.repos.Now.NowReportPlaces(ctx, asked); err == nil {
			near = now.NearOf(asked, found)
		} else {
			near = now.PlacesNear{}
		}
	}
	var exits *now.ExitIndex
	if slices.Contains(permitted, catalogue.ExitRegisterFamily) {
		var roads []string
		for _, e := range top {
			if e.Road != nil && !slices.Contains(roads, *e.Road) {
				roads = append(roads, *e.Road)
			}
		}
		junctions, err := s.repos.Now.NowJunctions(ctx, roads, []string{catalogue.ExitRegisterFamily})
		if t.Outcome = s.readOutcome(err); err != nil {
			return
		}
		x := now.ExitIndexOf(junctions, catalogue.ExitSlug)
		exits = &x
	}
	f, seen := now.BuildReports(top, near, exits, t.Seen.StaleAfter)
	t.Seen, t.Reports = seen, &f
	if len(f.Items) == 0 {
		t.Outcome = now.OutcomeEmpty
		return
	}
	t.Sources = f.ReportFamiliesShown()
	for _, v := range f.Items {
		t.Sources = credit(t.Sources, publishers(roads.RelayedFrom(v.Family, v.SourceKey)))
	}
	if f.ExitSlugsShown() {
		t.Sources = append(t.Sources, catalogue.ExitRegisterFamily)
	}
}

// nowJams answers the jams tile from the permitted families: the police
// sources' jams and, when permitted, the road operator's around the ten
// cities. Without the nationwide relay current the tile counts nothing
// and says so: no count is never an all-clear.
func (s *Service) nowJams(ctx context.Context, t *NowTile, permitted []string) {
	police := slices.DeleteFunc(slices.Clone(permitted), func(f string) bool { return !slices.Contains(now.JamPoliceFamilies(), f) })
	at := s.now()
	places := slices.DeleteFunc(slices.Clone(permitted), func(f string) bool { return f != now.JamPlacesFamily })
	rows, err := s.repos.Now.NowJamsPolice(ctx, police, places, at)
	if t.Outcome = s.readOutcome(err); err != nil {
		return
	}
	asked := slices.Contains(permitted, now.JamMotorwayFamily)
	var motorway []now.MotorwayJamRow
	if asked {
		motorway, err = s.repos.Now.NowJamsMotorway(ctx, []string{now.JamMotorwayFamily}, at)
		if t.Outcome = s.readOutcome(err); err != nil {
			return
		}
	}
	f, seen := now.BuildJams(rows, police, motorway, asked, t.Seen.StaleAfter)
	s.jamsWithoutCodes(f.Longest)
	t.Seen, t.Jams, t.Sources = seen, &f, f.Families
	for i := range f.Longest {
		t.Sources = credit(t.Sources, publishers(jamAuthors(&f.Longest[i].Line)))
	}
}

// credit is sources with those of more it does not hold.
func credit(sources, more []string) []string {
	for _, f := range more {
		if !slices.Contains(sources, f) {
			sources = append(sources, f)
		}
	}
	return sources
}

// slugFamilies are the register families the stations' slugs came from,
// each once, of those the key may read (the read asks no other; a family
// outside them is never credited).
func slugFamilies(rows []now.StationRow, permitted []string) []string {
	out := []string{}
	for _, r := range rows {
		if r.SlugFamily != nil && slices.Contains(permitted, *r.SlugFamily) && !slices.Contains(out, *r.SlugFamily) {
			out = append(out, *r.SlugFamily)
		}
	}
	return out
}

// creditedOf are the families a transit tile with figures credits, in the
// order the site shows their lines: the realtime reports, the timetable,
// and the gazetteer when a city it names is shown.
func creditedOf(permitted []string, cities bool) []string {
	out := []string{}
	for _, f := range permitted {
		if f != gazetteerFamily || cities {
			out = append(out, f)
		}
	}
	return out
}

// readOutcome is the outcome of a tile's read: ok, timeout when it missed
// its deadline, else unavailable.
func (s *Service) readOutcome(err error) now.Outcome {
	switch {
	case err == nil:
		return now.OutcomeOK
	case errors.Is(err, context.DeadlineExceeded) || (s.set.IsTimeout != nil && s.set.IsTimeout(err)):
		return now.OutcomeTimeout
	}
	return now.OutcomeUnavailable
}
