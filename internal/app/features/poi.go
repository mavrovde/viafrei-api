package features

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// Pois is the places-of-interest port.
type Pois interface {
	// Pois returns, best match first, up to places.PoiReach+1 places of
	// interest of the families that q asks for.
	Pois(ctx context.Context, q places.PoiQuery, families []string) ([]places.Poi, error)
	// Poi returns the open place of interest of the families whose key is
	// key, with its town, or places.ErrNotFound.
	Poi(ctx context.Context, key int64, families []string) (places.PoiPick, error)
	// PoisByKey returns the open places of interest of the families with the
	// keys, by key; one that is none of theirs is left out.
	PoisByKey(ctx context.Context, keys []int64, families []string) (map[int64]places.Poi, error)
}

// PoiAnswer is one page of a places-of-interest search.
type PoiAnswer struct {
	Pois []places.Poi
	// Total is how many matched, at most places.PoiReach.
	Total int
	// Beyond is set when more than places.PoiReach matched.
	Beyond bool
	Meta   Answer[struct{}]
}

// Pois answers "where is the X in Y" for key as the platform's search for a
// place of interest pages it: q.Limit matches from q.Offset.
func (s *Service) Pois(ctx context.Context, key access.Record, q places.PoiQuery) (PoiAnswer, error) {
	v, meta, err := listedOwn(ctx, s, key, "places", func(permitted []string) (PoiAnswer, []string, error) {
		all, err := s.poisOf(ctx, q, permitted)
		if err != nil {
			return PoiAnswer{}, nil, err
		}
		a := PoiAnswer{Beyond: len(all) > places.PoiReach}
		all = all[:min(len(all), places.PoiReach)]
		a.Total = len(all)
		a.Pois = all[min(q.Offset, len(all)):min(q.Offset+q.Limit, len(all))]
		var contributed []string
		for _, p := range a.Pois {
			contributed = append(contributed, p.Family)
		}
		return a, contributed, nil
	})
	v.Meta = meta
	return v, err
}

// poisOf are the places q asks for: by its text as the store matches it, and
// beside them those the text means without writing it on them: of the kind it
// names, and of the company it names with a legal form.
func (s *Service) poisOf(ctx context.Context, q places.PoiQuery, permitted []string) ([]places.Poi, error) {
	all, err := s.repos.Pois.Pois(ctx, q, permitted)
	if err != nil {
		return nil, err
	}
	if bare, ok := places.WithoutLegalForm(q.Name); ok {
		b := q
		b.Name = bare
		found, err := s.repos.Pois.Pois(ctx, b, permitted)
		if err != nil {
			return nil, err
		}
		all = places.JoinPois(all, places.SameCompany(found, bare))
	}
	read, ok := places.PoiKindRead(q)
	if !ok {
		return all, nil
	}
	hits, err := s.repos.Resolver.ResolveReads(permitted).PoiRows(ctx, read)
	if err != nil {
		return nil, err
	}
	keys, distanceM := places.HitKeys(hits)
	held, err := s.repos.Pois.PoisByKey(ctx, keys, permitted)
	if err != nil {
		return nil, err
	}
	var of []places.Poi
	for _, k := range keys {
		if p, ok := held[k]; ok {
			p.DistanceM = distanceM[k]
			of = append(of, p)
		}
	}
	return places.JoinPois(all, of), nil
}

// PoiPickAnswer is one place of interest picked by its key.
type PoiPickAnswer struct {
	Poi  places.PoiPick
	Meta Answer[struct{}]
}

// Poi answers the place of interest key names for key, as the platform's
// pick resolves it (places.PoiPick); places.ErrNotFound when none of a
// permitted family is open with it. It credits the place's family and,
// when the town is the nearest Gemeinde's, the gazetteer's.
func (s *Service) Poi(ctx context.Context, key access.Record, poiKey int64) (PoiPickAnswer, error) {
	v, meta, err := listedOwn(ctx, s, key, "places", func(permitted []string) (PoiPickAnswer, []string, error) {
		p, err := s.repos.Pois.Poi(ctx, poiKey, permitted)
		if err != nil {
			return PoiPickAnswer{}, nil, err
		}
		contributed := []string{p.Family}
		if p.TownFamily != "" {
			contributed = append(contributed, p.TownFamily)
		}
		return PoiPickAnswer{Poi: p}, contributed, nil
	})
	v.Meta = meta
	return v, err
}
