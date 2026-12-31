package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// NeighboursAnswer is the towns around a place with their provenance; a
// town's Roads is nil when its motorways were not read.
type NeighboursAnswer struct {
	Place      places.Place
	Neighbours []roads.Neighbour
	Meta       Answer[struct{}]
}

// PlaceNeighbours answers "which towns lie around this place" for key, as
// the platform's "Nachbarorte" card lists them: the place is read as
// getPlaceOverview reads it (its id or its slug), then the open BKG
// Gemeinden of q around it, its own Gemeinde left out, the q.Limit nearest,
// ordered the Großstädte first, then the Mittelstädte, then any other, each
// nearest first (roads.OrderNeighbours); HasMore when more lie within reach. Each town carries the motorways it
// is along (a named junction within its class reach), each at its nearest
// junction with that junction's lamp, by the one-junction view
// MotorwayCrossings judges a point with. The towns are the gazetteer's: a
// key that may not read it reads none (access.ErrNonePermitted). A key that
// may not read the location code list reads no motorway (Roads nil) and no
// lamp, and the answer is partial, as it is when a roads family is withheld. Credited are the gazetteer, the list when a town is
// along a motorway, and the roads and weather families a judged lamp
// consulted.
func (s *Service) PlaceNeighbours(ctx context.Context, key access.Record, id string, q roads.NeighboursQuery) (NeighboursAnswer, error) {
	reg, gate, err := s.gate(ctx, key)
	if err == nil {
		err = s.acceptance(ctx, reg)
	}
	if err != nil {
		return NeighboursAnswer{}, err
	}
	permitted, _, err := gate.Answer(access.Answering(reg, "places"))
	if err != nil {
		return NeighboursAnswer{}, err
	}
	if !gate.Permits(places.KreisFamily) {
		return NeighboursAnswer{}, access.ErrNonePermitted
	}
	stops, _, serr := gate.Answer(access.Answering(reg, "transit"))
	if serr != nil {
		stops = nil
	}
	place, err := s.repos.Places.Place(ctx, id, permitted, stops)
	if err != nil {
		return NeighboursAnswer{}, err
	}
	return s.neighboursOf(ctx, reg, gate, place, q)
}

// PlaceNeighboursAt answers "which towns lie around this point" for key,
// as the platform's "Nachbarorte" card lists them around a point (a fuel
// station's, a charging site's or an exit's block): a position on the cell
// grid the platform judges a German place (places.PositionFacts; else
// places.ErrOutsideGermany), the towns of q around it measured from it, the
// town it lies in not left out; otherwise as PlaceNeighbours.
func (s *Service) PlaceNeighboursAt(ctx context.Context, key access.Record, at geo.Point, q roads.NeighboursQuery) (NeighboursAnswer, error) {
	reg, gate, err := s.gate(ctx, key)
	if err == nil {
		err = s.acceptance(ctx, reg)
	}
	if err == nil {
		_, _, err = gate.Answer(access.Answering(reg, "places"))
	}
	if err == nil && !gate.Permits(places.KreisFamily) {
		err = access.ErrNonePermitted
	}
	if err != nil {
		return NeighboursAnswer{}, err
	}
	f, err := s.repos.MapLayers.PositionFacts(ctx, at)
	if err == nil && !f.InGermany() {
		err = places.ErrOutsideGermany
	}
	if err != nil {
		return NeighboursAnswer{}, err
	}
	return s.neighboursOf(ctx, reg, gate, places.Place{Location: at}, q)
}

// neighboursOf reads the towns of q around place, its own Gemeinde (none
// for a point) left out, for the key of reg under gate.
func (s *Service) neighboursOf(ctx context.Context, reg []access.Terms, gate access.Gate, place places.Place, q roads.NeighboursQuery) (NeighboursAnswer, error) {
	along := gate.Permits(CorridorFamily)
	var (
		fams                  roads.Families
		rpartial, weatherRead bool
	)
	if along {
		// The list is a roads family the key may read, so gate.Answer,
		// which refuses only for want of one, permits the lamps' read.
		fams, rpartial, weatherRead, _ = roadFamilies(reg, gate, false, nil)
	}
	now := s.now()
	kctx := provenance.WithKept(ctx) // a held read answers as of its read
	// One more than the limit tells whether more lie within the radius;
	// the card's towns are the limit nearest, ordered after.
	ask := q
	ask.Limit++
	read, err := s.repos.Motorways.PlaceNeighbours(kctx, place, ask, along, fams, now)
	if err != nil {
		return NeighboursAnswer{}, err
	}
	more := len(read.Neighbours) > q.Limit
	if more {
		read.Neighbours = read.Neighbours[:q.Limit]
	}
	listed, judged := false, false
	for i := range read.Neighbours {
		for k := range read.Neighbours[i].Roads {
			o := &read.Neighbours[i].Roads[k]
			listed = true
			p := read.Pages[roads.JunctionRef{Road: o.Road, Code: o.Code}]
			lamp, _ := roads.LampOf(p.Messages, warningLevels(p), sights(p, fams, rpartial, weatherRead, false, now))
			o.Lamp, judged = &lamp, true
		}
	}
	roads.OrderNeighbours(read.Neighbours)
	credited := []string{places.KreisFamily}
	if listed {
		credited = append(credited, CorridorFamily)
	}
	using := slices.Clone(credited)
	if judged {
		consulted, err := s.consultedIn(ctx, provenance.DatasetRoadEvents, fams.Roads)
		if err != nil {
			return NeighboursAnswer{}, err
		}
		warned, err := s.consultedIn(ctx, provenance.DatasetWarnings, fams.Weather)
		if err != nil {
			return NeighboursAnswer{}, err
		}
		credited = append(append(credited, consulted...), warned...)
	}
	slices.Sort(credited)
	credited = slices.Compact(credited)
	attributed, err := s.attributedUsing(ctx, credited, using)
	if err != nil {
		return NeighboursAnswer{}, err
	}
	partial := !along || rpartial
	return NeighboursAnswer{Place: place, Neighbours: read.Neighbours, Meta: Answer[struct{}]{Families: attributed, HasMore: more, Partial: partial, At: oldestRead(now, provenance.KeptReadAt(kctx))}}, nil
}
