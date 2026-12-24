package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// States is the port of a Land page's later sections.
type States interface {
	// StateWarnings returns the warnings of the families in force at now in
	// the Land, one per event, worst first, then by event.
	StateWarnings(ctx context.Context, land string, families []string, now time.Time) ([]weather.StateWarning, error)
	// StateEventsEnglish returns the issuer's English name of each event
	// the Land's warnings in force at now name, by its German name, with
	// the family it comes from; only of the families.
	StateEventsEnglish(ctx context.Context, land string, families []string, now time.Time) (map[string]weather.EventName, error)
	// StateAlerts returns the alert rows of the families' messages in force
	// at now that name a stop in the Land, and the instant they were read
	// at: now for a live read, a kept read's own instant (#402).
	StateAlerts(ctx context.Context, land string, families []string, now time.Time) ([]transit.StateAlertRow, time.Time, error)
	// LandTowns returns the Land's largest towns and its capitals'
	// Gemeinden (official keys capitals); with the motorway operator's
	// family among families, each town's situations in force at now placed
	// at their nearest Gemeinde within reach metres, and that family's
	// newest confirmation.
	LandTowns(ctx context.Context, land string, capitals, families []string, reach float64, now time.Time) (places.LandTownsRead, error)
}

// StateWarnings answers "which official warnings are in force in this Land"
// as the platform's Land page lists them (domain weather). An answer in
// English names each event by the issuer's English name where it issued
// one, credited to the family it comes from; the German name otherwise.
func (s *Service) StateWarnings(ctx context.Context, key access.Record, land string) ([]weather.StateWarning, Answer[struct{}], error) {
	return listed(ctx, s, key, "weather", provenance.DatasetWarnings, func(permitted []string) ([]weather.StateWarning, []string, error) {
		v, err := s.repos.States.StateWarnings(ctx, land, permitted, s.now())
		if err != nil {
			return nil, nil, err
		}
		var contributed []string
		for _, w := range v {
			contributed = append(contributed, w.Families...)
		}
		if s.lang(ctx) != "en" || !slices.ContainsFunc(v, func(w weather.StateWarning) bool { return w.Event != nil }) {
			return v, contributed, nil
		}
		names, err := s.repos.States.StateEventsEnglish(ctx, land, permitted, s.now())
		if err != nil {
			return nil, nil, err
		}
		for i, w := range v {
			if w.Event == nil {
				continue
			}
			if en, ok := names[*w.Event]; ok {
				v[i].Event = &en.Name
				v[i].Families = append(slices.Clone(w.Families), en.Family)
				contributed = append(contributed, en.Family)
			}
		}
		return v, contributed, nil
	})
}

// StateAlertsAnswer is the answer to "which service alerts are in force in
// this Land": at most the asked number of messages, and how many there are.
type StateAlertsAnswer struct {
	Alerts []transit.StateAlert
	Total  int
	Meta   Answer[struct{}]
}

// StateAlerts answers "which service alerts are in force in this Land" as
// the platform's Land page tells them (domain transit): one per message, the
// messages naming most lines first; at most limit.
func (s *Service) StateAlerts(ctx context.Context, key access.Record, land string, limit int) (StateAlertsAnswer, error) {
	total := 0
	var readAt time.Time
	// Every Land's alerts read the same families: their provenance may come
	// from a kept read, as their rows do (#402).
	pctx := provenance.WithKept(ctx)
	v, meta, err := listed(pctx, s, key, "transit", provenance.DatasetAlerts, func(permitted []string) ([]transit.StateAlert, []string, error) {
		rows, at, err := s.repos.States.StateAlerts(ctx, land, permitted, s.now())
		readAt = at
		v := transit.StateAlertsOf(rows, land)
		total = len(v)
		v = v[:min(limit, len(v))]
		var contributed []string
		for _, a := range v {
			contributed = append(contributed, a.CarriedBy...)
		}
		return v, contributed, err
	})
	// Rows or provenance read from a kept read (#402) are as of their read.
	meta.At = oldestRead(meta.At, readAt, provenance.KeptReadAt(pctx))
	texts := make([]freeText, len(v))
	for i := range v {
		texts[i] = alertText(&v[i].Header, v[i].CarriedBy, "", nil, &v[i].Translation)
	}
	s.translateTexts(ctx, meta.Families, texts)
	return StateAlertsAnswer{Alerts: v, Total: total, Meta: meta}, err
}
