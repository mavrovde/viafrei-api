package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// postcodes answers a place search of kind postcode for key, as the
// platform's place search offers a typed postcode: the postcodes the text
// names (places.ParsePostcode), in postcode order, of the places families
// the key may read; a text that names no postcode answers none, and a town
// typed with a postcode keeps it only when it is the postcode's own. A
// postcode credits the addresses that carry it and, when none of them names
// its town, the gazetteer that does, as a label (#364).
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
		items                     []places.Place
		more                      bool
		contributed, listed, labs []string
	)
	if pq, ok := places.ParsePostcode(q.Text, q.Limit); ok {
		read, m, err := s.repos.Places.Postcodes(ctx, pq, permitted)
		if err != nil {
			return Answer[places.Place]{}, err
		}
		more = m
		for _, p := range read {
			if !pq.TownAnswers(p) {
				continue
			}
			items = append(items, p.Place(q.At))
			contributed, listed = append(contributed, p.Family), append(listed, p.Family)
			if p.TownFamily != "" && !slices.Contains(contributed, p.TownFamily) {
				contributed = append(contributed, p.TownFamily)
			}
			if p.TownFamily != "" {
				labs = append(labs, p.TownFamily)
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
	fams = provenance.MarkLabels(fams, labs, listed)
	return Answer[places.Place]{Items: items, HasMore: more, Families: fams, Partial: partial, At: s.now()}, nil
}
