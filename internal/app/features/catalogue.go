package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Catalogue is the port of the motorway catalogue.
type Catalogue interface {
	// Motorways returns the motorways q keeps, with the situations of
	// families counted, and the families of the situations in force at now
	// on any road of the register (the families its counts state), and the
	// instant they were read at when they come from a kept read (#402);
	// zero when read at now.
	Motorways(ctx context.Context, q roads.CatalogueQuery, families []string, now time.Time) ([]roads.Motorway, []string, time.Time, error)
	// RoadLamps returns, from one snapshot and by road, what the lamp of
	// each road states over the whole road in both directions, as
	// SituationsOnRoad's page carries it (Messages, Warnings, Sources,
	// Confirmations, States, Coverage); a page lists no situation.
	RoadLamps(ctx context.Context, refs []string, fams roads.Families, now time.Time) (map[string]roads.Page, error)
}

// MotorwaysAnswer is the motorway catalogue answer.
type MotorwaysAnswer struct {
	Motorways []roads.Motorway
	Meta      Answer[struct{}]
}

// Motorways answers the motorway catalogue for key, from the roads families
// it may read, each motorway with the lamp its own conditions answer states.
func (s *Service) Motorways(ctx context.Context, key access.Record, q roads.CatalogueQuery) (MotorwaysAnswer, error) {
	var (
		counted []string
		readAt  time.Time
	)
	// The catalogue's families are the same on every Land page: their
	// provenance may come from a kept read, as its rows do (#402).
	pctx := provenance.WithKept(ctx)
	v, meta, err := listed(pctx, s, key, "roads", "", func(permitted []string) ([]roads.Motorway, []string, error) {
		// An answer credits what the site's motorway index credits: the
		// families whose situations its counts state (on any motorway, a
		// count of none included) and the register of the motorways it
		// lists, when the key may read it. With no situation anywhere, the
		// families consulted are named, and none of their conditions is
		// carried (the platform's rule for an answer that states no row).
		q.SummaryFresh = s.set.MotorwaySummaryFresh
		read := q
		if q.Near != nil {
			if err := s.nearPlace(ctx, q.Near); err != nil {
				return nil, nil, err
			}
			read.Limit = roads.CatalogueDefaultLimit
			read.Near = nil
		}
		ms, c, at, err := s.repos.Catalogue.Motorways(ctx, read, permitted, s.now())
		counted, readAt = c, at
		if err == nil && q.Near != nil {
			// Around a position (the platform's index around a remembered
			// place): the motorways whose overview line lies within the
			// radius, nearest first.
			var lines []roads.MapLine
			if lines, err = s.repos.MapLayers.MotorwayLines(ctx); err != nil {
				return nil, nil, err
			}
			kept := make(map[string]struct{}, len(ms))
			for _, m := range ms {
				kept[m.Road] = struct{}{}
			}
			var eligible []roads.MapLine
			for _, line := range lines {
				if _, ok := kept[line.Road]; ok {
					eligible = append(eligible, line)
				}
			}
			ms = roads.AroundOf(ms, roads.MotorwaysNear(eligible, q.Near.At, q.Near.RadiusKm), q.Limit)
		}
		return ms, motorwayFamilies(ms, c, permitted), err
	})
	if err != nil {
		return MotorwaysAnswer{}, err
	}
	if len(counted) == 0 {
		meta.Families = provenance.Unconditioned(meta.Families)
	}
	lampsAt, err := s.motorwayLamps(ctx, key, v)
	if err != nil {
		return MotorwaysAnswer{}, err
	}
	// A list, lamps or provenance read from a kept read (#402) are as of
	// their read: the answer is as of the oldest.
	meta.At = oldestRead(meta.At, readAt, lampsAt, provenance.KeptReadAt(pctx))
	return MotorwaysAnswer{Motorways: v, Meta: meta}, nil
}

// motorwayFamilies are the families counted and the registers of the listed
// motorways (the road's and its junctions') the key may read, each once,
// sorted; empty when none.
func motorwayFamilies(ms []roads.Motorway, counted, permitted []string) []string {
	out := slices.Clone(counted)
	for _, m := range ms {
		for _, f := range append([]string{m.Family}, m.Registers...) {
			if f != "" && slices.Contains(permitted, f) {
				out = append(out, f)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// motorwayLamps sets each motorway's lamp as MotorwayConditions states it
// for the whole road in both directions: the same families, sight and rule,
// read for every motorway listed in one read (a conditions read per
// motorway cost the list most of its budget, #141). It answers the instant
// the lamps were read at when they come from a kept read (#402), else zero.
func (s *Service) motorwayLamps(ctx context.Context, key access.Record, ms []roads.Motorway) (time.Time, error) {
	if len(ms) == 0 {
		return time.Time{}, nil
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return time.Time{}, err
	}
	fams, partial, weatherRead, err := roadFamilies(reg, gate, false, nil)
	if err != nil {
		return time.Time{}, err
	}
	now := s.now()
	refs := make([]string, len(ms))
	for i, m := range ms {
		refs[i] = m.Road
	}
	pages, err := s.repos.Catalogue.RoadLamps(ctx, refs, fams, now)
	if err != nil {
		return time.Time{}, err
	}
	var readAt time.Time
	for i := range ms {
		p := pages[ms[i].Road]
		// A kept page is sighted as of its read, as a Land's kept page is.
		at := now
		if !p.ReadAt.IsZero() {
			at, readAt = p.ReadAt, p.ReadAt
		}
		ms[i].Lamp, _ = roads.LampOf(p.Messages, warningLevels(p), sights(p, fams, partial, weatherRead, false, at))
	}
	return readAt, nil
}

// oldestRead is the oldest of at and the read instants that are set.
func oldestRead(at time.Time, reads ...time.Time) time.Time {
	for _, r := range reads {
		if !r.IsZero() && r.Before(at) {
			at = r
		}
	}
	return at
}

// nearPlace settles the place the motorways are listed around, as the
// platform's index around a remembered place reads it: a chosen Gemeinde
// at its centroid, or a position on the cell grid judged a German place.
// Neither is a German place: places.ErrOutsideGermany, the index staying
// the country's.
func (s *Service) nearPlace(ctx context.Context, near *roads.NearQuery) error {
	if near.AGS != "" {
		p, err := s.repos.MapLayers.GemeindeCentroid(ctx, near.AGS)
		if err == nil && p == nil {
			err = places.ErrOutsideGermany
		}
		if err == nil {
			near.At = roads.LatLon{Lat: p.Lat, Lon: p.Lon}
		}
		return err
	}
	f, err := s.repos.MapLayers.PositionFacts(ctx, geo.Point{Lat: near.At.Lat, Lon: near.At.Lon})
	if err == nil && !f.InGermany() {
		err = places.ErrOutsideGermany
	}
	return err
}
