package features

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// RoadFactsAnswer are the lasting facts of one road, whether its page holds
// something lasting (nil: not known yet, or no source may decide it), and their
// provenance.
type RoadFactsAnswer struct {
	Road      catalogue.RoadPage
	Facts     catalogue.RoadFacts
	Permanent *bool
	// Kinds are the stored messages and city roadworks on the road by their
	// kind (now.MessageKind), the most frequent first.
	Kinds []RoadMessageKind
	Meta  Answer[struct{}]
}

// RoadMessageKind is how many stored messages of a kind a road has, and the
// families they are of, sorted.
type RoadMessageKind struct {
	Kind     string
	Total    int
	Families []string
}

// messageKinds are the kinds of ms, the most frequent first.
func messageKinds(ms []catalogue.RoadMessage) []RoadMessageKind {
	out := []RoadMessageKind{}
	for _, m := range ms {
		kind := cmp.Or(m.WorkKind, now.MessageKind(m.Family, m.EventType))
		i := slices.IndexFunc(out, func(k RoadMessageKind) bool { return k.Kind == kind })
		if i < 0 {
			i, out = len(out), append(out, RoadMessageKind{Kind: kind})
		}
		out[i].Total += m.Total
		if at, ok := slices.BinarySearch(out[i].Families, m.Family); !ok {
			out[i].Families = slices.Insert(out[i].Families, at, m.Family)
		}
	}
	slices.SortFunc(out, func(a, b RoadMessageKind) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Kind, b.Kind))
	})
	return out
}

// lastingFamilies are the families that decide which roads hold something
// lasting: the location-code list, the gazetteer and the sources whose messages
// the road pages read, each only when every key may read it for every use and
// no switch of the instance is against it, so the list is the same for every
// key; none without the first two.
func lastingFamilies(reg []access.Terms, gate access.Gate) []string {
	var out []string
	named := 0
	for _, t := range reg {
		register := t.Family == catalogue.ExitRegisterFamily || t.Family == catalogue.GazetteerFamily
		_, messages := catalogue.RoadPageLand(t.Family)
		if (!register && !messages) || !t.Open() || gate.Refused(t.Family) == access.Disabled {
			continue
		}
		if register {
			named++
		}
		out = append(out, t.Family)
	}
	if named < 2 {
		return nil
	}
	slices.Sort(out)
	return out
}

// lastingRoads are the road pages that hold something lasting, nil when no
// source may decide it: the answer then says permanent of no road, which is
// logged as an error, since only the terms or a switch of the location-code
// list or the gazetteer do that.
func (s *Service) lastingRoads(ctx context.Context, reg []access.Terms, gate access.Gate) (*[]catalogue.LastingRoad, error) {
	families := lastingFamilies(reg, gate)
	if families == nil {
		s.log.Error("no source may decide which roads are permanent: the location-code list and the gazetteer must both be registered, open to every key for every use and not switched off",
			"kind", "lasting_roads_undecided", "families", []string{catalogue.ExitRegisterFamily, catalogue.GazetteerFamily})
		return nil, nil
	}
	out, err := s.repos.Pages.LastingRoads(ctx, families)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RoadFacts answers "what is there on this federal road (or this Land's
// road), whatever happens on it" for key: the Länder and Gemeinden it
// passes, its junctions, the motorway junctions near it, what the stored
// messages on it sum up to, and the filling stations, charging sites and car
// parks at it of the domains the key's plan has. A road none of the sources
// names (roadExists) is roads.ErrUnknownRoad.
// The page slugs of stations and sites are ViaFrei's own site's.
func (s *Service) RoadFacts(ctx context.Context, key access.Record, p catalogue.RoadPage) (RoadFactsAnswer, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return RoadFactsAnswer{}, err
	}
	// Without the gazetteer a Land's road is not told from another Land's of
	// its number.
	if !gate.Permits(catalogue.ExitRegisterFamily) || !gate.Permits(catalogue.GazetteerFamily) {
		return RoadFactsAnswer{}, access.ErrNonePermitted
	}
	out := RoadFactsAnswer{Road: p}
	energy, parking := key.Plan.Has("energy"), key.Plan.Has("parking")
	works := cityWorkFamilies(reg)
	answering := func(reg []access.Terms) []string {
		fams := slices.Concat(p.Families(access.Answering(reg, "roads")), works, []string{catalogue.ExitRegisterFamily, catalogue.GazetteerFamily})
		for _, t := range reg {
			// What nobody may read yet, and what a person must accept first,
			// is never read here and takes nothing from the answer.
			if ((t.Domain == "energy" && energy) || (t.Domain == "parking" && parking)) && len(t.UseClasses) > 0 && !t.AcceptanceRequired {
				fams = append(fams, t.Family)
			}
		}
		return fams
	}
	facts, meta, err := listedFrom(ctx, s, key, answering, "", true, func(permitted []string) (catalogue.RoadFacts, []string, error) {
		f, ok, err := s.repos.Pages.RoadFacts(ctx, p, permitted)
		if err != nil {
			return f, nil, err
		}
		if given := permittedOf(works, permitted); len(given) > 0 {
			on, err := s.repos.Pages.RoadWorkCounts(ctx, p, given)
			if err != nil {
				return f, nil, err
			}
			f.Messages, ok = append(f.Messages, on...), ok || len(on) > 0
		}
		if !ok {
			if err := s.roadExists(ctx, key, p); err != nil {
				return f, nil, err
			}
		}
		credits := slices.Concat([]string{catalogue.ExitRegisterFamily, catalogue.GazetteerFamily}, f.Fuel.Families, f.Charging.Families, f.Parking.Families)
		for _, m := range f.Messages {
			credits = append(credits, m.Family)
		}
		if !key.Plan.Has(access.ScopeSite) {
			for _, o := range []catalogue.RoadObjects{f.Fuel, f.Charging} {
				for i := range o.Nearest {
					o.Nearest[i].Slug = nil
				}
			}
		}
		slices.Sort(credits)
		return f, slices.Compact(credits), nil
	})
	if err != nil {
		return RoadFactsAnswer{}, err
	}
	lasting, err := s.lastingRoads(ctx, reg, gate)
	if err != nil && !errors.Is(err, catalogue.ErrNotComputed) {
		return RoadFactsAnswer{}, err
	}
	if lasting != nil {
		permanent := slices.ContainsFunc(*lasting, func(r catalogue.LastingRoad) bool { return r.Slug == p.Slug() })
		out.Permanent = &permanent
	}
	out.Facts, out.Meta, out.Kinds = facts, meta, messageKinds(facts.Messages)
	return out, nil
}
