package features

import (
	"context"
	"errors"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// NearbyMotorway is one motorway of the what-is-around answer's motorways
// category: the motorway by its nearest junction, its row of the motorway
// catalogue (its situations now by kind, its lamp, its longest delay; nil
// when the catalogue holds none), and the motorway operator's plans and
// switched strategies on it (nil when the key may read no plan source).
type NearbyMotorway struct {
	roads.NearestMotorway
	Motorway *roads.Motorway
	Plans    *PlansAnswer
}

// nearbyMotorways answers the motorways category into out, as the
// platform's place page's motorway card reads it: the motorways nearest
// the position by their nearest junction, three at most, then their
// catalogue rows and their plans, each motorway's plans read on their own.
// Credited are the location code list when a motorway is listed, the
// catalogue's families when one is, and the plans' sources.
func (s *Service) nearbyMotorways(ctx context.Context, key access.Record, q NearbyQuery, out *NearbyAnswer) (Answer[struct{}], error) {
	ms, m, err := listedOwn(ctx, s, key, "roads", func(permitted []string) ([]roads.NearestMotorway, []string, error) {
		ms, err := s.repos.Nearby.NearestMotorways(ctx, q.At.At, NearbyPerCategory, permitted)
		var contributed []string
		if len(ms) > 0 {
			contributed = []string{roads.TMCRegisterFamily}
		}
		return ms, contributed, err
	})
	if err != nil {
		return m, err
	}
	items := make([]NearbyMotorway, len(ms))
	fams, partial := slices.Clone(m.Families), m.Partial
	if len(ms) > 0 {
		cat, err := s.Motorways(ctx, key, roads.CatalogueQuery{Limit: roads.CatalogueDefaultLimit})
		if err != nil {
			return m, err
		}
		fams, partial = append(fams, cat.Meta.Families...), partial || cat.Meta.Partial
		for i, x := range ms {
			items[i].NearestMotorway = x
			if k := slices.IndexFunc(cat.Motorways, func(c roads.Motorway) bool { return c.Road == x.Road }); k >= 0 {
				row := cat.Motorways[k]
				items[i].Motorway = &row
			}
			p, err := s.MotorwayPlans(ctx, key, x.Road)
			if errors.Is(err, access.ErrNonePermitted) || errors.Is(err, roads.ErrUnknownRoad) {
				continue
			}
			if err != nil {
				return m, err
			}
			items[i].Plans = &p
			fams, partial = append(fams, p.Meta.Families...), partial || p.Meta.Partial
			m.At = oldestRead(m.At, p.Meta.At) // a kept read's plans are as of it
		}
	}
	fams = uniqueFamilies(fams)
	out.Motorways = &Answer[NearbyMotorway]{Items: items, Families: fams, Partial: partial, At: m.At}
	return Answer[struct{}]{Families: fams, Partial: partial, At: m.At}, nil
}

// uniqueFamilies are fams, each family once, in their first order.
func uniqueFamilies(fams []provenance.Family) []provenance.Family {
	out := []provenance.Family{}
	for _, f := range fams {
		if !slices.ContainsFunc(out, func(g provenance.Family) bool { return g.Source.Family == f.Source.Family }) {
			out = append(out, f)
		}
	}
	return out
}
