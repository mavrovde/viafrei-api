package features

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// postcodes answers a place search of kind postcode for key, as the
// platform's place search offers a typed postcode: the one whole postcode
// the text names (places.ParsePostcode), of the places families the key may
// read, at most one row and never more to page; a text that names no
// postcode answers none, and a town typed with a postcode keeps it only
// when it is the postcode's own. data-steward ruling 2026-12-04 (#364):
// Produced Work, whole postcode only; a prefix or paged list is a
// Derivative Database (ODbL § 4.4 (b)).
//
// A row credits the OpenStreetMap addresses it is computed from (their
// attribution carries ODbL's share-alike offer) and, when none of them
// names its town, the gazetteer that does, as a label; an empty answer
// credits nothing.
func (s *Service) postcodes(ctx context.Context, key access.Record, q places.Query) (Answer[places.Place], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Answer[places.Place]{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "places"))
	if err != nil {
		return Answer[places.Place]{}, err
	}
	var (
		items             []places.Place
		contributed, labs []string
	)
	if pq, ok := places.ParsePostcode(q.Text); ok {
		p, err := s.repos.Places.Postcode(ctx, pq, permitted)
		if err != nil {
			return Answer[places.Place]{}, err
		}
		if p != nil && pq.TownAnswers(*p) {
			items, contributed = []places.Place{p.Place(q.At)}, []string{p.Family}
			if p.TownFamily != "" {
				contributed, labs = append(contributed, p.TownFamily), []string{p.TownFamily}
			}
		}
	}
	if err := gate.Check(contributed); err != nil {
		return Answer[places.Place]{}, err
	}
	fams, err := s.creditsOf(ctx, contributed)
	if err != nil {
		return Answer[places.Place]{}, err
	}
	fams = provenance.MarkLabels(fams, labs, []string{places.PostcodeFamily})
	return Answer[places.Place]{Items: items, Families: fams, Partial: partial, At: s.now()}, nil
}
