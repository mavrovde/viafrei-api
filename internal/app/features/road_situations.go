package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// RoadSituation is one reading on a road page with the platform's kind of
// its type, whether it closes the road (its own words or its kind), and the
// group the road page shows it in (empty: not shown).
type RoadSituation struct {
	catalogue.RoadSituationRow
	Kind, Group string
}

// RoadSituationsAnswer is one road's readings, newest first, whether the
// read held more than were asked, and their provenance.
type RoadSituationsAnswer struct {
	Road  catalogue.RoadPage
	Items []RoadSituation
	More  bool
	Meta  Answer[struct{}]
}

// RoadSituations answers "which closures and roadworks are on this federal
// road (or this Land's road) now, announced, or ended in the last days" for
// key, as the platform's road page reads them: every reading of the road
// page families of the roads domain the key may read (all for a federal
// road, the Land's own for a Land's road), limit at most, with the Gemeinde
// nearest each point when the key may read the gazetteer. Credited are the
// families of the readings listed and the gazetteer when a Gemeinde is
// named.
func (s *Service) RoadSituations(ctx context.Context, key access.Record, p catalogue.RoadPage, limit int) (RoadSituationsAnswer, error) {
	at := s.now()
	answering := func(reg []access.Terms) []string {
		return append(p.Families(access.Answering(reg, "roads")), gazetteerFamily)
	}
	a, meta, err := listedFrom(ctx, s, key, answering, "", true, func(permitted []string) (RoadSituationsAnswer, []string, error) {
		named := slices.Contains(permitted, gazetteerFamily)
		fams := p.Families(permitted)
		out := RoadSituationsAnswer{Road: p, Items: []RoadSituation{}}
		if len(fams) == 0 {
			return out, nil, nil
		}
		rows, err := s.repos.Pages.RoadSituations(ctx, p, fams, at, limit)
		if err != nil {
			return out, nil, err
		}
		if len(rows) > limit {
			rows, out.More = rows[:limit], true
		}
		var contributed []string
		for _, r := range rows {
			if !named {
				r.GemAGS, r.GemName, r.GemSlug = nil, nil, nil
			}
			if r.GemAGS != nil {
				contributed = append(contributed, gazetteerFamily)
			}
			s.eachWithoutCodes(r.Family, nil, &r.PlaceText, &r.DetailText)
			kind := now.EventTypeKind(r.EventType)
			r.Closes = r.Closes || kind == "closure"
			out.Items = append(out.Items, RoadSituation{RoadSituationRow: r, Kind: kind, Group: r.Group(at)})
			contributed = append(contributed, r.Family)
		}
		slices.Sort(contributed)
		return out, slices.Compact(contributed), nil
	})
	if err != nil {
		return RoadSituationsAnswer{}, err
	}
	meta.At = at
	a.Meta = meta
	return a, nil
}
