package features

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Now is the port of Germany now's reads.
type Now interface {
	// NowPunctuality reads every area's punctuality of the families.
	NowPunctuality(ctx context.Context, families []string) ([]now.AreaRow, error)
	// NowStations reads the main stations' last half hour, each named by
	// the register's rows of the families.
	NowStations(ctx context.Context, families []string) ([]now.StationRow, error)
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
func (s *Service) Now(ctx context.Context, key access.Record, topics []now.Topic) (NowAnswer, error) {
	if !key.Plan.Has(access.ScopeSite) {
		return NowAnswer{}, ErrScopeDenied
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return NowAnswer{}, err
	}
	held := map[string]bool{}
	for _, t := range reg {
		held[t.Family] = true
	}
	// split is the asked families the key may read, and those it may not
	// (or the register does not hold).
	split := func(asked ...string) (permitted, missing []string) {
		for _, f := range asked {
			if held[f] && gate.Permits(f) {
				permitted = append(permitted, f)
			} else {
				missing = append(missing, f)
			}
		}
		return permitted, missing
	}
	stale := s.set.NowStale
	stationFamilies, _ := split(access.Answering(reg, "transit")...)
	tiles := make([]NowTile, len(topics))
	var wg sync.WaitGroup
	for i, topic := range topics {
		tiles[i] = NowTile{Topic: topic, Cadence: s.set.NowCadence, Seen: now.Seen{StaleAfter: stale}, Sources: []string{}, Missing: []string{}}
		t := &tiles[i]
		permitted, missing := split(transit.TripUpdatesFamily, timetableFamily, gazetteerFamily)
		if topic == now.Station {
			permitted, missing = split(transit.TripUpdatesFamily, timetableFamily)
		}
		t.Missing = append(t.Missing, missing...)
		if !slices.Contains(permitted, transit.TripUpdatesFamily) {
			t.Outcome = now.OutcomeWithheld
			continue
		}
		wg.Go(func() {
			ctx := ctx
			if s.set.PartDeadline > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, s.set.PartDeadline)
				defer cancel()
			}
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
				rows, err := s.repos.Now.NowStations(ctx, stationFamilies)
				if t.Outcome = s.readOutcome(err); err != nil {
					return
				}
				st, seen := now.BuildStations(rows, stale)
				t.Seen, t.Stations = seen, &st
				if st.Reporting == 0 {
					t.Outcome = now.OutcomeEmpty
					return
				}
				t.Sources = creditedOf(permitted, false)
			}
		})
	}
	wg.Wait()
	var credited []string
	partial := false
	for _, t := range tiles {
		credited = append(credited, t.Sources...)
		partial = partial || len(t.Missing) > 0 || t.Outcome == now.OutcomeWithheld
	}
	fams, err := s.creditsOf(ctx, credited)
	if err != nil {
		return NowAnswer{}, err
	}
	return NowAnswer{Tiles: tiles, Meta: Answer[struct{}]{Families: fams, Partial: partial, At: s.now()}}, nil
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
