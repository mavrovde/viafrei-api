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
	// LeftOut are the kinds not read because the answer reads no more
	// (roads.ContextOthers.Max).
	LeftOut []string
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
// code has no rule for, by their word, those named in asked alone when it
// names any: nearest first, within the largest radius a source states for the
// kind, else the question's own for it. left are the kinds beyond o.Max: the ones
// kept are those of the best ranked source, then those of the smallest
// radius, which say most of the very place asked.
func otherRules(o roads.ContextOthers, stated map[string][]answers.PlaceKind, permitted, asked []string, set *answers.Set) (rules []roads.ContextNearRule, left []string) {
	radii, rank := map[string]int{}, map[string]int{}
	for _, f := range permitted {
		for _, k := range stated[f] {
			if ruledElsewhere(k.Kind) || len(asked) > 0 && !slices.Contains(asked, k.Kind) {
				continue
			}
			r := set.Of(f).Rank
			if was, there := rank[k.Kind]; there {
				r = min(r, was)
			}
			radii[k.Kind], rank[k.Kind] = max(radii[k.Kind], k.RadiusM), r
		}
	}
	for kind, r := range radii {
		radii[kind] = cmp.Or(o.Within, r, o.Radii[kind], o.RadiusM)
	}
	kinds := slices.SortedFunc(maps.Keys(radii), func(a, b string) int {
		return cmp.Or(cmp.Compare(rank[a], rank[b]), cmp.Compare(radii[a], radii[b]), cmp.Compare(a, b))
	})
	if len(kinds) > o.Max {
		kinds, left = kinds[:o.Max], slices.Sorted(slices.Values(kinds[o.Max:]))
	}
	slices.Sort(kinds)
	for _, kind := range kinds {
		rules = append(rules, roads.ContextNearRule{Kind: kind, RadiusM: float64(radii[kind]), Limit: o.Limit, Nearest: true})
	}
	return rules, left
}

// nameGroup calls the group as a source of its entries names their kind, the
// nearest that does: in lang, else in the language of the answer's own texts
// beside it, else in German.
func nameGroup(g *roads.ContextGroup, stated map[string][]answers.PlaceKind, lang string) {
	fams := make([]string, len(g.Items))
	for i, e := range g.Items {
		fams[i] = e.Family
	}
	g.Name, g.Language = kindName(g.Kind, fams, stated, lang)
}

// kindName is what the first of the families that names the kind calls it, and
// in which language (nameGroup's order); nil when none does.
func kindName(kind string, fams []string, stated map[string][]answers.PlaceKind, lang string) (name, language *string) {
	for _, l := range []string{lang, AnswerLanguageOf(lang), "de"} {
		for _, f := range fams {
			for _, k := range stated[f] {
				if name := k.Names[l]; k.Kind == kind && name != "" {
					return &name, &l
				}
			}
		}
	}
	return nil, nil
}

// kindLanguage is the language the kinds are named in: the message language
// asked, else that of the answer's own texts.
func (s *Service) kindLanguage(ctx context.Context) string {
	if l, ok := MessageLanguageOf(ctx); ok {
		return l
	}
	return s.lang(ctx)
}

// RoadContext answers what stands around a position beside the traffic:
// each kind's nearest entries with its count, and the public traffic
// cameras. The kinds are those of q's rules and every other one a source the
// key may read states itself. The families of the entries it lists are
// credited; an answer that lists none credits none.
func (s *Service) RoadContext(ctx context.Context, key access.Record, q roads.ContextQuery) (RoadContextAnswer, error) {
	q.Now = s.now()
	set := answers.Current()
	var stated map[string][]answers.PlaceKind
	var left []string
	v, meta, err := listedFrom(ctx, s, key, func(reg []access.Terms) []string {
		stated = kindsStated(reg, set)
		return roadContextFamilies(reg, stated)
	}, "", true, func(permitted []string) (roads.ContextNear, []string, error) {
		var others []roads.ContextNearRule
		others, left = otherRules(q.Others, stated, permitted, q.Kinds, set)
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
	out := RoadContextAnswer{Groups: roads.ContextGroups(v.Rows), Cameras: v.Cameras, CamerasTotal: v.CamerasTotal, LeftOut: left, Meta: meta}
	lang := s.kindLanguage(ctx)
	asked := map[string]float64{}
	for _, r := range q.Rules {
		asked[r.Kind] = r.RadiusM
	}
	for i := range out.Groups {
		g := &out.Groups[i]
		g.RadiusM = int(asked[g.Kind])
		nameGroup(g, stated, lang)
	}
	var texts []freeText
	for i := range out.Groups {
		for j := range out.Groups[i].Items {
			e := &out.Groups[i].Items[j]
			texts = append(texts, contextText(e.Kind, []string{e.Family}, e.Detail, &e.At, &e.DetailTranslation))
		}
	}
	s.translateTexts(ctx, meta.Families, texts)
	for _, k := range q.Kinds {
		if _, known := asked[k]; !known && !slices.Contains(left, k) {
			out.Unknown = append(out.Unknown, k)
		}
	}
	return out, err
}
