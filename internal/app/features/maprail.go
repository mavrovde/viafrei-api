package features

import (
	"context"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// MapRailDelaysAnswer is the live map's rail delay layer.
type MapRailDelaysAnswer struct {
	// Lines are its credits as the platform's layer states them, as plain
	// text: its share-alike notice, then the attribution of each family
	// credited, one a line; empty when it draws no station.
	Lines string
	// Items are the stations it draws, in the live map's order.
	Items []transit.MapDelayItem
	Meta  Answer[struct{}]
}

// MapRailDelays answers the live map's rail delay layer for key in lang
// (empty: the instance's language),
// as the platform's map draws it (its share-alike layer): of the stations
// of the rail station layer, those whose departures of the next hour, as
// the station disruption counts them, make the rail Ampel yellow (late) or
// red (bad) (transit.MapDelayStateOf), from the transit families key may
// read. It credits, as the platform does, the register and the realtime
// families of the stations it draws, and none when it draws none.
func (s *Service) MapRailDelays(ctx context.Context, key access.Record, lang string) (MapRailDelaysAnswer, error) {
	transitFamilies := func(reg []access.Terms) []string { return access.Answering(reg, "transit") }
	v, meta, err := listedFrom(ctx, s, key, transitFamilies, "", true, func(permitted []string) ([]transit.MapDelayItem, []string, error) {
		board, err := s.repos.MapLayers.MapRailDelays(ctx, permitted, s.set.MapDelayChunk)
		if err != nil {
			return nil, nil, err
		}
		items := []transit.MapDelayItem{}
		var contributed []string
		for _, st := range board.Stations {
			if state := transit.MapDelayStateOf(st.Counts); state != nil {
				items = append(items, transit.MapDelayItem{Slug: st.Slug, State: *state, Label: st.Name})
				contributed = append(contributed, st.Families...)
			}
		}
		if len(items) == 0 {
			return items, nil, nil
		}
		contributed = append(contributed, transit.MapDelayFamily)
		slices.Sort(contributed)
		return items, slices.Compact(contributed), nil
	})
	if err != nil {
		return MapRailDelaysAnswer{}, err
	}
	a := MapRailDelaysAnswer{Items: v, Meta: meta}
	if len(v) > 0 {
		if lang == "" {
			lang = s.set.Language
		}
		texts := make([]string, len(meta.Families))
		for i, f := range meta.Families {
			texts[i] = f.Source.AttributionText
		}
		a.Lines = strings.Join(append([]string{transit.MapDelayNotice(lang, texts)}, texts...), "\n")
	}
	return a, nil
}
