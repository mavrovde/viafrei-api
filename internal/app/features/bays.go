package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// chargingBays tallies the on-street EV bays beside each site, as the
// platform's charging card counts them beside a charger, of the parking
// families the key may read: none when it may read none, or when no bay
// read is wired. It returns the families of the bays tallied.
func (s *Service) chargingBays(ctx context.Context, reg []access.Terms, gate access.Gate, sites []energy.Site, now time.Time) ([]string, error) {
	if s.repos.Bays == nil || len(sites) == 0 {
		return nil, nil
	}
	permitted, _, err := gate.Answer(access.Answering(reg, "parking"))
	if err != nil {
		return nil, nil //nolint:nilerr // a key of no parking family reads no bay; the charging answer stands
	}
	at := make([]geo.Point, len(sites))
	for i, v := range sites {
		at[i] = v.Location
	}
	tallies, err := s.repos.Bays.ChargingBays(ctx, at, permitted, now)
	if err != nil {
		return nil, err
	}
	var fams []string
	for i, b := range tallies {
		sites[i].Bay = &b
		fams = append(fams, b.Families...)
	}
	slices.Sort(fams)
	return slices.Compact(fams), nil
}

// Bays reads the on-street bays a municipality publishes.
type Bays interface {
	// Bays returns the bays q asks for, of the families.
	Bays(ctx context.Context, q parking.BayQuery, families []string) (parking.Bays, error)
	// ChargingBays tallies the on-street EV bays of the families with a
	// sensor within energy.BayReachM of each position, each bay at the
	// position it is nearest to, its reading current while younger than
	// parking.BayStateFreshS at now: the tallies by the position's index,
	// a position of none left out.
	ChargingBays(ctx context.Context, at []geo.Point, families []string, now time.Time) (map[int]energy.Bay, error)
}

// BaysAnswer is a bay read with its provenance.
type BaysAnswer struct {
	parking.Bays
	Meta Answer[struct{}]
}

// ParkingBays answers the on-street bays of a kind near a position, as the
// platform's parking search answers kind=disabled_badge: a state counts
// only while fresh, a sensor-less site is never free, and the families of
// the listed bays are credited.
func (s *Service) ParkingBays(ctx context.Context, key access.Record, q parking.BayQuery) (BaysAnswer, error) {
	q.Now = s.now()
	v, meta, err := listedOwn(ctx, s, key, "parking", func(permitted []string) (parking.Bays, []string, error) {
		b, err := s.repos.Bays.Bays(ctx, q, permitted)
		if err != nil {
			return b, nil, err
		}
		var fams []string
		for _, x := range b.Items {
			fams = append(fams, x.Family)
		}
		slices.Sort(fams)
		return b, slices.Compact(fams), nil
	})
	texts := make([]freeText, len(v.Items))
	for i := range v.Items {
		b := &v.Items[i]
		texts[i] = origin{family: b.Family}.hours(b.ReservedWhen, &b.ReservedWhenTranslation)
	}
	s.translateTexts(ctx, meta.Families, texts)
	return BaysAnswer{Bays: v, Meta: meta}, err
}
