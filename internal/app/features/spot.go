package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
)

// Spots is the port of "use my location" at an object.
type Spots interface {
	// SpotCandidates reads the objects with a page around one precise
	// position, of families, each kind within its reach of r.
	SpotCandidates(ctx context.Context, lat, lon float64, families []string, r spot.Rules) ([]spot.Candidate, error)
}

// spotFamilies are the families the lookup reads: the energy families
// (fuel and charging) and the transit families (stations), each with its
// scope, and the location code list (rest areas) with the scope roads.
func spotFamilies(reg []access.Terms, key access.Record) []string {
	var out []string
	for _, sc := range []access.Scope{"energy", "transit"} {
		if key.Plan.Has(sc) {
			out = append(out, access.Answering(reg, string(sc))...)
		}
	}
	if key.Plan.Has("roads") {
		for _, t := range reg {
			if t.Family == catalogue.ExitRegisterFamily && !slices.Contains(out, t.Family) {
				out = append(out, t.Family)
			}
		}
	}
	return out
}

// Spot answers which object's page a precise position of accuracy a.Acc
// is at: one read around it, one decision. False: none, or a position not
// asked (outside Germany, a fix too vague). The answer credits the chosen
// object's family alone. The position is never kept, logged or part of an
// error.
func (s *Service) Spot(ctx context.Context, key access.Record, a spot.Ask) (spot.Hit, bool, Answer[struct{}], error) {
	type found struct {
		hit spot.Hit
		ok  bool
	}
	if !a.Valid(s.set.Spot) {
		return spot.Hit{}, false, Answer[struct{}]{At: s.now()}, nil
	}
	f, ans, err := listedFrom(ctx, s, key, func(reg []access.Terms) []string { return spotFamilies(reg, key) }, "", true,
		func(permitted []string) (found, []string, error) {
			cands, err := s.repos.Spots.SpotCandidates(ctx, a.Lat, a.Lon, permitted, s.set.Spot)
			if err != nil {
				return found{}, nil, err
			}
			c, ok := s.set.Spot.Choose(cands, a.Acc)
			if !ok {
				return found{}, nil, nil
			}
			h, ok := spot.HitOf(c)
			if !ok {
				return found{}, nil, nil
			}
			return found{hit: h, ok: true}, []string{c.Family}, nil
		})
	return f.hit, f.ok, ans, err
}
