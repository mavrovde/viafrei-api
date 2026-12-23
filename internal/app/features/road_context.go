package features

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// RoadContext is the port to what a road authority publishes around a
// position beside its messages.
type RoadContext interface {
	// RoadContext returns the context entries and the traffic cameras q
	// asks for, of the given families.
	RoadContext(ctx context.Context, q roads.ContextQuery, families []string) (roads.ContextNear, error)
}

// RoadContextAnswer is the road context around a position with its
// provenance.
type RoadContextAnswer struct {
	Groups       []roads.ContextGroup
	Cameras      []roads.TrafficCamera
	CamerasTotal int
	// Unknown are the kinds asked that no rule and no source the key may
	// read names.
	Unknown []string
	Meta    Answer[struct{}]
}

// kindsStated are the kinds of places the register's sources state
// themselves, by source: those of the sources open to every key and use
// alone, as the statement reads no row of another one.
func kindsStated(reg []access.Terms, set *answers.Set) map[string][]answers.PlaceKind {
	out := map[string][]answers.PlaceKind{}
	for _, t := range reg {
		if k := set.PlaceKinds(t.Family); len(k) > 0 && t.Open() {
			out[t.Family] = k
		}
	}
	return out
}

// roadContextFamilies are the families that can answer for the road context:
// the roads families, the parking ones, whose loading bays it names, and
// those that state a kind of place themselves, whatever they are of.
func roadContextFamilies(reg []access.Terms, stated map[string][]answers.PlaceKind) []string {
	all := slices.Concat(access.Answering(reg, "roads"), access.Answering(reg, "parking"), slices.Collect(maps.Keys(stated)))
	slices.Sort(all)
	return slices.Compact(all)
}

// ruledElsewhere reports whether a kind has its rule in the code: one of this
// answer's, or one of the parking answer's own.
func ruledElsewhere(kind string) bool {
	return roads.ContextRuled(kind) || slices.ContainsFunc(parking.ContextRules, func(r parking.ContextRule) bool { return r.Kind == kind })
}

// otherRules are the rules of the kinds the permitted sources state and the
// code has no rule for, by their word: nearest first, within the largest
// radius a source states for the kind, else the question's own.
func otherRules(o roads.ContextOthers, stated map[string][]answers.PlaceKind, permitted []string) []roads.ContextNearRule {
	radii := map[string]int{}
	for _, f := range permitted {
		for _, k := range stated[f] {
			if !ruledElsewhere(k.Kind) {
				radii[k.Kind] = max(radii[k.Kind], k.RadiusM)
			}
		}
	}
	out := make([]roads.ContextNearRule, 0, len(radii))
	for _, kind := range slices.Sorted(maps.Keys(radii)) {
		out = append(out, roads.ContextNearRule{Kind: kind, RadiusM: float64(cmp.Or(radii[kind], o.RadiusM)), Limit: o.Limit, Nearest: true})
	}
	return out
}

// nameGroup calls the group as a source of its entries names their kind, the
// nearest that does: in lang, else in German.
func nameGroup(g *roads.ContextGroup, stated map[string][]answers.PlaceKind, lang string) {
	for _, l := range []string{lang, "de"} {
		for _, e := range g.Items {
			for _, k := range stated[e.Family] {
				if name := k.Names[l]; k.Kind == g.Kind && name != "" {
					g.Name, g.Language = &name, &l
					return
				}
			}
		}
	}
}

// RoadContext answers what stands around a position beside the traffic:
// each kind's nearest entries with its count, and the public traffic
// cameras. The kinds are those of q's rules and every other one a source the
// key may read states itself. The families of the entries it lists are
// credited; an answer that lists none credits none.
func (s *Service) RoadContext(ctx context.Context, key access.Record, q roads.ContextQuery) (RoadContextAnswer, error) {
	q.Now = s.now()
	var stated map[string][]answers.PlaceKind
	v, meta, err := listedFrom(ctx, s, key, func(reg []access.Terms) []string {
		stated = kindsStated(reg, answers.Current())
		return roadContextFamilies(reg, stated)
	}, "", true, func(permitted []string) (roads.ContextNear, []string, error) {
		others := otherRules(q.Others, stated, permitted)
		if len(q.Kinds) > 0 {
			others = slices.DeleteFunc(others, func(r roads.ContextNearRule) bool { return !slices.Contains(q.Kinds, r.Kind) })
		}
		q.Rules = slices.Concat(q.Rules, others)
		v, err := s.repos.RoadContext.RoadContext(ctx, q, permitted)
		var fams []string
		for _, r := range v.Rows {
			fams = append(fams, r.Family)
		}
		for _, c := range v.Cameras {
			fams = append(fams, c.Family)
		}
		slices.Sort(fams)
		return v, slices.Compact(fams), err
	})
	out := RoadContextAnswer{Groups: roads.ContextGroups(v.Rows), Cameras: v.Cameras, CamerasTotal: v.CamerasTotal, Meta: meta}
	lang, ok := MessageLanguageOf(ctx)
	if !ok {
		lang = s.lang(ctx)
	}
	asked := map[string]float64{}
	for _, r := range q.Rules {
		asked[r.Kind] = r.RadiusM
	}
	for i := range out.Groups {
		g := &out.Groups[i]
		g.RadiusM = int(asked[g.Kind])
		nameGroup(g, stated, lang)
	}
	for _, k := range q.Kinds {
		if _, known := asked[k]; !known {
			out.Unknown = append(out.Unknown, k)
		}
	}
	return out, err
}
