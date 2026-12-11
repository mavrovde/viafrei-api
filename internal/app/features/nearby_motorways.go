package features

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// NearbyMotorway is one motorway of the what-is-around answer's motorways
// category: the motorway by its nearest junction, its row of the motorway
// catalogue (its situations now by kind, its lamp, its longest delay; nil
// when the catalogue holds none), the motorway operator's plans and
// switched strategies on it (nil when the key may read no plan source), and
// its lamp at that junction (exit-local), judged as a town's road along it
// is (PlaceNeighbours), nil when none is judged.
type NearbyMotorway struct {
	roads.NearestMotorway
	Motorway *roads.Motorway
	Plans    *PlansAnswer
	Lamp     *roads.Lamp
}

// nearbyMotorways answers the motorways category into out, as the
// platform's place page's motorway card reads it: the motorways nearest
// the position by their nearest junction, three at most, then their
// catalogue rows and their plans, each motorway's plans read on their own,
// and each one's lamp at its nearest junction, the junctions read at once.
// Credited are the location code list when a motorway is listed, the
// catalogue's families when one is, the plans' sources, and the roads and
// weather families the junctions' lamps consulted.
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
		}
		lamps, lpartial, err := s.junctionLamps(ctx, key, items, m.At)
		if err != nil {
			return m, err
		}
		fams, partial = append(fams, lamps...), partial || lpartial
	}
	fams = uniqueFamilies(fams)
	out.Motorways = &Answer[NearbyMotorway]{Items: items, Families: fams, Partial: partial, At: m.At}
	return Answer[struct{}]{Families: fams, Partial: partial, At: m.At}, nil
}

// junctionLamps judges each of items' lamp at its nearest junction, as a
// town's road along a motorway is judged (PlaceNeighbours): the junctions'
// pages of the roads and weather families the key may read at now, all in
// one read. It answers the families the judgement consulted and whether a
// roads family was out of the key's reach.
func (s *Service) junctionLamps(ctx context.Context, key access.Record, items []NearbyMotorway, now time.Time) ([]provenance.Family, bool, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return nil, false, err
	}
	// The motorways are listed from a roads family the key may read, so
	// gate.Answer, which refuses only for want of one, permits the lamps'
	// read.
	fams, partial, weatherRead, _ := roadFamilies(reg, gate, false, nil)
	refs := make([]roads.JunctionRef, len(items))
	for i, x := range items {
		refs[i] = roads.JunctionRef{Road: x.Road, Code: x.Code}
	}
	pages, err := s.repos.Motorways.JunctionPages(ctx, refs, fams, now)
	if err != nil {
		return nil, false, err
	}
	for i := range items {
		p := pages[refs[i]]
		lamp, _ := roads.LampOf(p.Messages, warningLevels(p), sights(p, fams, partial, weatherRead, false, now))
		items[i].Lamp = &lamp
	}
	consulted, err := s.consultedIn(ctx, provenance.DatasetRoadEvents, fams.Roads)
	if err != nil {
		return nil, false, err
	}
	warned, err := s.consultedIn(ctx, provenance.DatasetWarnings, fams.Weather)
	if err != nil {
		return nil, false, err
	}
	credited := append(consulted, warned...)
	slices.Sort(credited)
	attributed, err := s.attributed(ctx, slices.Compact(credited))
	return attributed, partial, err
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
