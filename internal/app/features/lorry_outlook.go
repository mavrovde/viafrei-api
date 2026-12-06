package features

import (
	"context"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

// LorryBanOutlook is the lorry-ban calendar of a route crossing the Länder
// states, from now over the days after today, as the platform's motorway
// page states it in its rules block. It reads no storage: the calendar is
// the curated truck_ban rules restated as code, so it is attributed, like
// a rule topic, to each rules family the key may read.
func (s *Service) LorryBanOutlook(ctx context.Context, key access.Record, states []string, days int) (rules.BanOutlook, Answer[struct{}], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return rules.BanOutlook{}, Answer[struct{}]{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "rules"))
	if err != nil {
		return rules.BanOutlook{}, Answer[struct{}]{}, err
	}
	fams, err := s.provenanceOf(ctx, nil, permitted)
	if err != nil {
		return rules.BanOutlook{}, Answer[struct{}]{}, err
	}
	now := s.now()
	return rules.LorryBanOutlook(states, now, days), Answer[struct{}]{Families: fams, Partial: partial, At: now}, nil
}
