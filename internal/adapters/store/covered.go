package store

import (
	"context"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// What a covered cell holds.
const (
	coveredStreets = "streets"
	coveredSites   = "sites"
	coveredCoaches = "coaches"
)

// coveredCell is one cell of a grid of a twentieth of a degree that holds a
// part of a measured street, a counting site or a coach stop, of any source.
type coveredCell struct {
	what string
	y, x int
}

// coveredDegree is a cell's width and height.
const coveredDegree = 0.05

// WithCoveredSnapshot keeps the covered cells, which KeepCovered reads again
// every ttl, and trusts a read no older than staleFor; ttl 0 keeps none
// (db.covered_snapshot_ttl and db.covered_stale_for).
func (s *Store) WithCoveredSnapshot(ttl, staleFor time.Duration) *Store {
	s.covers.ttl, s.covers.staleFor = ttl, max(ttl, staleFor)
	return s
}

// CoveredSnapshot reports how often the covered cells are read again, which
// is how long a new city takes to be answered, and how long a read is
// trusted at most.
func (s *Store) CoveredSnapshot() (ttl, staleFor time.Duration) {
	return s.covers.ttl, s.covers.staleFor
}

// KeepCovered reads the covered cells at once and again every ttl until ctx
// ends. A failed read is logged at warn and tried again at the next tick;
// once the last good one is older than staleFor, every question is read
// from storage. A no-op without WithCoveredSnapshot.
func (s *Store) KeepCovered(ctx context.Context) {
	if s.covers.ttl <= 0 {
		return
	}
	s.covers.keep(ctx, func(ctx context.Context) error { return s.covers.refresh(ctx, s.nowFn, s.readCovered) }, s.log,
		"store: the background read of the covered areas failed; the last one is trusted until it is db.covered_stale_for old, then every question is read")
}

func (s *Store) readCovered(ctx context.Context) ([]coveredCell, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]coveredCell, error) {
		out := []coveredCell{}
		for _, st := range []stmt{coveredCity, coveredCoach} {
			rows, _ := run(ctx, tx, st)
			got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (coveredCell, error) {
				var c coveredCell
				err := r.Scan(&c.what, &c.y, &c.x)
				return c, err
			})
			if err != nil {
				return nil, err
			}
			out = append(out, got...)
		}
		return out, nil
	})
}

// mayHold reports whether what may lie within radiusM of at: false only when
// a trusted read of the covered cells says that it cannot, so storage need
// not be asked and no permit is taken. The cells are those of every source,
// also of one the key may not read, and the reach is taken a little wide (a
// hundredth and 100 m, for the ellipsoid and a long street's curve), so a
// doubt is a read.
func (s *Store) mayHold(what string, at geo.Point, radiusM float64) bool {
	cells, trusted := s.covers.trusted(s.nowFn)
	if !trusted {
		return true
	}
	const degreeM = 110_500 // no degree of latitude is shorter
	dLat := (1.01*radiusM + 100) / degreeM
	dLon := dLat / math.Max(math.Cos((math.Abs(at.Lat)+dLat)*math.Pi/180), 0.01)
	cell := func(v float64) int { return int(math.Floor(v / coveredDegree)) }
	south, north, west, east := cell(at.Lat-dLat), cell(at.Lat+dLat), cell(at.Lon-dLon), cell(at.Lon+dLon)
	for _, c := range cells {
		if c.what == what && c.y >= south && c.y <= north && c.x >= west && c.x <= east {
			return true
		}
	}
	return false
}
