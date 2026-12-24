package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Lorry is the port of the lorry rows.
type Lorry interface {
	LorryRules(ctx context.Context, q roads.LorryQuery, families []string) ([]roads.LorryRule, error)
	// PlaceLorry returns each lorry network's facts around at, and the
	// long-lorry roads near it, of families.
	PlaceLorry(ctx context.Context, at geo.Point, families []string) (roads.PlaceLorryFacts, error)
}

// LorryAnswer is the answer of where a lorry may go.
type LorryAnswer struct {
	Rules []roads.LorryRule
	Meta  Answer[struct{}]
}

// LorryRules answers "where may a lorry, or a long lorry, go" for key, from
// the roads families it may read.
func (s *Service) LorryRules(ctx context.Context, key access.Record, q roads.LorryQuery) (LorryAnswer, error) {
	v, meta, err := listed(ctx, s, key, "roads", provenance.DatasetLorry, func(permitted []string) ([]roads.LorryRule, []string, error) {
		rs, err := s.repos.Lorry.LorryRules(ctx, q, permitted)
		var fams []string
		for _, r := range rs {
			fams = append(fams, r.Family)
		}
		return rs, fams, err
	})
	var texts []freeText
	for i := range v {
		x := &v[i]
		texts = append(texts, lorryTexts(x.Family, nil, x.Street, x.PublishedText, x.Days, x.Exceptions, q.At, &x.LorryTexts)...)
	}
	s.translateTexts(ctx, meta.Families, texts)
	return LorryAnswer{Rules: v, Meta: meta}, err
}

// PlaceLorryAnswer is the lorry facts around a place: each network's facts
// with the families they credit (Credited, by network, in the facts'
// order), the long-lorry roads with theirs (LongCredited), and the meta
// crediting every one once.
type PlaceLorryAnswer struct {
	Facts        roads.PlaceLorryFacts
	Credited     [][]string
	LongCredited []string
	Meta         Answer[struct{}]
}

// PlaceLorry answers "what holds for a lorry around here" for key, as the
// platform's road card reads it: each lorry network's restrictions and
// priority sections around at and the long-lorry roads near it, from the
// roads families the key may read. A network credits the families of the
// facts it states (roads.PlaceLorry.Credited), the long-lorry roads theirs.
func (s *Service) PlaceLorry(ctx context.Context, key access.Record, at geo.Point) (PlaceLorryAnswer, error) {
	out := PlaceLorryAnswer{}
	v, meta, err := listedOwn(ctx, s, key, "roads", func(permitted []string) (roads.PlaceLorryFacts, []string, error) {
		f, err := s.repos.Lorry.PlaceLorry(ctx, at, slices.DeleteFunc(roads.LorryFamilies(), func(f string) bool { return !slices.Contains(permitted, f) }))
		var fams []string
		out.Credited = make([][]string, len(f.Networks))
		for i, n := range f.Networks {
			out.Credited[i] = n.Credited(permitted)
			fams = append(fams, out.Credited[i]...)
		}
		out.LongCredited = []string{}
		for _, l := range f.Long {
			if !slices.Contains(out.LongCredited, l.Family) {
				out.LongCredited = append(out.LongCredited, l.Family)
			}
		}
		return f, append(fams, out.LongCredited...), err
	})
	var texts []freeText
	for _, n := range v.Networks {
		for i := range n.Restrictions {
			x := &n.Restrictions[i]
			texts = append(texts, lorryTexts(x.Family, x.Families, x.Street, x.PublishedText, x.Days, x.Exceptions, &geo.Point{Lat: x.Lat, Lon: x.Lon}, &x.LorryTexts)...)
		}
	}
	s.translateTexts(ctx, meta.Families, texts)
	out.Facts, out.Meta = v, meta
	return out, err
}
