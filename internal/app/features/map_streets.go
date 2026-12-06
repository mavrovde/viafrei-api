package features

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
)

// MapStreetsAnswer is the street layer of one map frame.
type MapStreetsAnswer struct {
	Band    streets.Band
	Classes []streets.Class
	Meta    Answer[struct{}]
}

// MapStreets answers the street layer of the frame f for key, as the
// platform's maps draw it under their marks: the OpenStreetMap streets of
// the frame's band, per class, the classes a map can draw
// (streets.Drawable). A key that may not read the street database is
// refused (access.ErrNonePermitted). The database is credited when a class
// is drawn, so its credit and its share-alike offer are stated exactly when
// a street is (the platform prints both only under a map that draws one).
func (s *Service) MapStreets(ctx context.Context, key access.Record, f streets.Frame) (MapStreetsAnswer, error) {
	v, meta, err := listedFrom(ctx, s, key, streetFamilies, "", true, func([]string) ([]streets.Class, []string, error) {
		rows, err := s.repos.MapLayers.MapStreets(ctx, f)
		if err != nil {
			return nil, nil, err
		}
		drawn := streets.Drawable(rows)
		if len(drawn) == 0 {
			return drawn, nil, nil
		}
		return drawn, []string{streets.Family}, nil
	})
	if err != nil {
		return MapStreetsAnswer{}, err
	}
	return MapStreetsAnswer{Band: streets.BandOf(f), Classes: v, Meta: meta}, nil
}

// streetFamilies are the families the street layer may name: the street
// database.
func streetFamilies(reg []access.Terms) []string {
	var out []string
	for _, t := range reg {
		if t.Family == streets.Family {
			out = append(out, t.Family)
		}
	}
	return out
}
