package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// PlacesAlongAnswer is the towns card of a motorway with its provenance.
type PlacesAlongAnswer struct {
	Road   string
	Places []roads.AlongPlace
	Meta   Answer[struct{}]
}

// MotorwayPlaces answers "which towns lie along this motorway" for key, as
// the platform's motorway page lists them on its towns card: the open BKG
// Gemeinden within their class's reach of a junction of the road, each once
// at its nearest junction, in the order of the road, then the larger first
// (roads.AlongInRoadOrder); each with its official website where one is held
// and the motorways it is along, each at its nearest junction with that
// junction's lamp, by the one-junction view MotorwayCrossings judges a point
// with (as PlaceNeighbours relates a town and its motorways). The card is
// read from the gazetteer and the location code list: a key that may not
// read both reads none (access.ErrNonePermitted). Credited are the gazetteer
// and the list when a town is listed, and the roads and weather families a
// judged lamp consulted; the websites (Wikidata, CC0) need no credit. A road
// the register does not hold is roads.ErrUnknownRoad.
func (s *Service) MotorwayPlaces(ctx context.Context, key access.Record, road string) (PlacesAlongAnswer, error) {
	// A kept read of the motorway's page answers as of its read, and the
	// answer is never newer than its oldest kept read (WithKept).
	ctx = provenance.WithKept(ctx)
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return PlacesAlongAnswer{}, err
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return PlacesAlongAnswer{}, err
	}
	if !gate.Permits(CorridorFamily) || !gate.Permits(places.KreisFamily) {
		return PlacesAlongAnswer{}, access.ErrNonePermitted
	}
	fams, partial, weatherRead, err := roadFamilies(reg, gate, false, nil)
	if err != nil {
		return PlacesAlongAnswer{}, err
	}
	now := s.now()
	read, err := s.repos.Motorways.MotorwayPlaces(ctx, r.Ref, fams, now)
	if err != nil {
		return PlacesAlongAnswer{}, err
	}
	judged := false
	for i := range read.Places {
		for k := range read.Places[i].Roads {
			o := &read.Places[i].Roads[k]
			p := read.Pages[roads.JunctionRef{Road: o.Road, Code: o.Code}]
			lamp, _ := roads.LampOf(p.Messages, warningLevels(p), sights(p, fams, partial, weatherRead, false, now))
			o.Lamp, judged = &lamp, true
		}
	}
	var credited []string
	if len(read.Places) > 0 {
		credited = append(credited, places.KreisFamily, CorridorFamily)
	}
	using := slices.Clone(credited)
	if judged {
		consulted, err := s.consultedIn(ctx, provenance.DatasetRoadEvents, fams.Roads)
		if err != nil {
			return PlacesAlongAnswer{}, err
		}
		warned, err := s.consultedIn(ctx, provenance.DatasetWarnings, fams.Weather)
		if err != nil {
			return PlacesAlongAnswer{}, err
		}
		credited = append(append(credited, consulted...), warned...)
	}
	slices.Sort(credited)
	credited = slices.Compact(credited)
	attributed, err := s.attributedUsing(ctx, credited, using)
	if err != nil {
		return PlacesAlongAnswer{}, err
	}
	return PlacesAlongAnswer{Road: r.Ref, Places: read.Places, Meta: Answer[struct{}]{Families: attributed, Partial: partial, At: oldestRead(now, provenance.KeptReadAt(ctx))}}, nil
}
