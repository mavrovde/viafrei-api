package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// CarParksAlongAnswer is OpenStreetMap's car parks of a motorway, each at
// its junction.
type CarParksAlongAnswer struct {
	Road     string
	CarParks []roads.PlacedCarPark
	// NotListed is how many car parks the bound per junction left out.
	NotListed int
	// Junctions is whether the key may read the junctions' register, so
	// each car park names its junction.
	Junctions bool
	Meta      Answer[struct{}]
}

// carParkFamilies are the families a motorway's car-park list may name:
// OpenStreetMap's places and the junctions' register.
func carParkFamilies(reg []access.Terms) []string {
	var out []string
	for _, t := range reg {
		if t.Family == parking.OSMFamily || t.Family == CorridorFamily {
			out = append(out, t.Family)
		}
	}
	return out
}

// CarParksAlong answers "where can I park off this motorway" for key as the
// platform's motorway page lists OpenStreetMap's car parks: at each of the
// road's junctions those within roads.CarParkJunctionM, whoever may park
// there, at most parking.motorway_per_junction, one per parking name and rule
// within parking.OSMSameSiteM; by junction, those a visitor's car may use
// first, each part nearest first. The
// junctions' points are a filter: their register is credited, and each car
// park names its junction, only when the key may read it. A road the
// register does not hold is roads.ErrUnknownRoad.
func (s *Service) CarParksAlong(ctx context.Context, key access.Record, road string) (CarParksAlongAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return CarParksAlongAnswer{}, err
	}
	out := CarParksAlongAnswer{Road: r.Ref}
	_, meta, err := listedFrom(ctx, s, key, carParkFamilies, "", true, func(permitted []string) (struct{}, []string, error) {
		if !slices.Contains(permitted, parking.OSMFamily) {
			// Only the junctions' register is permitted: no car park is read.
			return struct{}{}, nil, nil
		}
		v, err := s.repos.Parking.CarParksAlong(ctx, r.Ref, []string{parking.OSMFamily})
		if err != nil {
			return struct{}{}, nil, err
		}
		out.CarParks, out.NotListed = roads.FoldCarParks(v), roads.CarParksNotRead(v)
		if len(out.CarParks) == 0 {
			return struct{}{}, nil, nil
		}
		out.Junctions = slices.Contains(permitted, CorridorFamily)
		contributed := []string{parking.OSMFamily}
		if out.Junctions {
			contributed = append(contributed, CorridorFamily)
		}
		return struct{}{}, contributed, nil
	})
	if err != nil {
		return CarParksAlongAnswer{}, err
	}
	out.Meta = meta
	return out, nil
}

// CarParkPage is the page from the entry from up to to of the car parks of
// CarParksAlong with what each states of itself, and for one without a name the
// street that says where it is; the unnamed spaces along one street are one
// entry, on the page of the first of them (roads.Detailed), so a page may hold
// fewer than were asked.
func (s *Service) CarParkPage(ctx context.Context, list []roads.PlacedCarPark, from, to int) ([]roads.PlacedCarPark, error) {
	if from >= to {
		return nil, nil
	}
	keys := make([]int64, 0, to-from)
	for _, c := range list[from:to] {
		keys = append(keys, c.Key)
	}
	before := roads.KerbsBefore(list, from)
	all := slices.Concat(before, list[from:to])
	wanted := roads.StreetsWanted(all)
	at := make([]geo.Point, len(wanted))
	for i, n := range wanted {
		at[i] = all[n].At
	}
	d, err := s.repos.Parking.CarParkDetails(ctx, keys, at, []string{parking.OSMFamily})
	if err != nil {
		return nil, err
	}
	return roads.Detailed(all, len(before), wanted, d), nil
}
