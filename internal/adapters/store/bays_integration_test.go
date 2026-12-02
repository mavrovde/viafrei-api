//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// The bays are read as the platform's bay read decides on them: a sensor's
// state counts for three hours after its newest message, a sensor-less site
// is never a reading, the counts cover the whole radius, and only the asked
// kind is read.
func TestBaysReadAsThePlatformsBayRead(t *testing.T) {
	st := seeded(t)
	n := plant(t, `insert into vf_seed.street_bay (bay_id, bay_kind, street, house_number, postcode, city, location, state, state_at, spaces, reserved_when, source_ref)
values ('dortmund:fresh', 'disabled', 'Kuhstraße', '12', '44137', 'Testdorf', 'SRID=4326;POINT(7.0000 50.0000)', 'free', now() - interval '1 hour', null, null, 'dortmund_parksensoren_bays'),
       ('dortmund:old', 'disabled', 'Kuhstraße', '14', '44137', 'Testdorf', 'SRID=4326;POINT(7.0010 50.0000)', 'occupied', now() - interval '4 hours', null, null, 'dortmund_parksensoren_bays'),
       ('dortmund:none', 'disabled', null, null, null, null, 'SRID=4326;POINT(7.0020 50.0000)', null, null, null, null, 'dortmund_parksensoren_bays'),
       ('dortmund:site', 'disabled', 'Markt', null, null, 'Testdorf', 'SRID=4326;POINT(7.0030 50.0000)', null, null, 3, 'werktags', 'dortmund_parksensoren_bays'),
       ('dortmund:ev', 'ev_charging', null, null, null, null, 'SRID=4326;POINT(7.0001 50.0000)', 'free', now(), null, null, 'dortmund_parksensoren_bays'),
       ('dortmund:far', 'disabled', null, null, null, null, 'SRID=4326;POINT(7.5000 50.0000)', 'free', now(), null, null, 'dortmund_parksensoren_bays')`)
	if n != 6 {
		t.Fatalf("planted %d of 6", n)
	}
	fams := []string{"dortmund_parksensoren_bays"}
	q := parking.BayQuery{At: geo.Point{Lat: 50, Lon: 7}, RadiusM: 2000, Kind: "disabled", Limit: 2, Now: time.Now()}
	b, err := st.Bays(bounded(t), q, fams)
	// Expected from the platform's rules: four disabled bays in the radius,
	// three with a sensor; only t:fresh reads free (t:old is past three
	// hours); t:site stands for 3 spaces.
	want := parking.BayCounts{Total: 4, Sensors: 3, Free: 1, Occupied: 0, StaticSites: 1, StaticSpaces: 3}
	if err != nil || b.Counts != want || len(b.Items) != 2 || b.Items[0].ID != "dortmund:fresh" || b.Items[1].ID != "dortmund:old" ||
		b.Items[0].State == nil || *b.Items[0].State != "free" || b.Items[1].State != nil || b.Items[1].MessageAt == nil {
		t.Fatalf("read %+v %v", b, err)
	}
	q.Limit = 10
	if b, err = st.Bays(bounded(t), q, fams); err != nil || len(b.Items) != 4 || b.Items[3].ID != "dortmund:site" || b.Items[3].Sensor() ||
		*b.Items[3].Spaces != 3 || b.Items[3].State != nil {
		t.Errorf("all %+v %v", b.Items, err)
	}
	q.OnlyFree = true
	if b, err = st.Bays(bounded(t), q, fams); err != nil || len(b.Items) != 1 || b.Items[0].ID != "dortmund:fresh" {
		t.Errorf("free only %+v %v", b.Items, err)
	}
	q.OnlyFree, q.Kind = false, "ev_charging"
	if b, err = st.Bays(bounded(t), q, fams); err != nil || len(b.Items) != 1 || b.Items[0].ID != "dortmund:ev" {
		t.Errorf("ev %+v %v", b.Items, err)
	}
	if b, err = st.Bays(bounded(t), q, []string{"other"}); err != nil || len(b.Items) != 0 {
		t.Errorf("another family %+v %v", b.Items, err)
	}
}

// chargingBaysSeed: on latitude 50 (0.0001 degrees of longitude about 7 m),
// the EV bays around two chargers A (7.0) and B (7.0003): ev1 7 m from A,
// free an hour ago; ev2 4 m from B, occupied ten minutes ago; ev3 7 m from
// B, last read four hours ago; ev4 beside A with no sensor (two spaces);
// ev5 72 m from A; a disabled bay at A; ev6 at A of another family.
var chargingBaysSeed = []string{
	`insert into vf_seed.street_bay (bay_id, bay_kind, location, state, state_at, spaces, source_ref)
values ('dortmund:ev1', 'ev_charging', 'SRID=4326;POINT(7.0001 50.0000)', 'free', now() - interval '1 hour', null, 'dortmund_parksensoren_bays'),
       ('dortmund:ev2', 'ev_charging', 'SRID=4326;POINT(7.00025 50.0000)', 'occupied', now() - interval '10 minutes', null, 'dortmund_parksensoren_bays'),
       ('dortmund:ev3', 'ev_charging', 'SRID=4326;POINT(7.0002 50.0000)', 'free', now() - interval '4 hours', null, 'dortmund_parksensoren_bays'),
       ('dortmund:ev4', 'ev_charging', 'SRID=4326;POINT(7.0000 50.00005)', null, null, 2, 'dortmund_parksensoren_bays'),
       ('dortmund:ev5', 'ev_charging', 'SRID=4326;POINT(7.0010 50.0000)', 'free', now(), null, 'dortmund_parksensoren_bays'),
       ('dortmund:dis', 'disabled', 'SRID=4326;POINT(7.0000 50.0000)', 'free', now(), null, 'dortmund_parksensoren_bays'),
       ('frankfurt:ev6', 'ev_charging', 'SRID=4326;POINT(7.0000 50.0000)', 'free', now(), null, 'frankfurt_behindertenparkplaetze')`,
}

// The EV bays beside chargers are tallied as the platform's charging card
// tallies them: a bay with a sensor within 25 m, at the charger it is
// nearest to, its reading current for three hours.
func TestTheEVBaysBesideChargersAreTalliedAtTheNearest(t *testing.T) {
	st, cp := private(t, chargingBaysSeed...)
	ctx := bounded(t)
	a, b, c := geo.Point{Lat: 50, Lon: 7}, geo.Point{Lat: 50, Lon: 7.0003}, geo.Point{Lat: 50, Lon: 8}
	fams := []string{"dortmund_parksensoren_bays"}
	now := time.Now()
	got, err := st.ChargingBays(ctx, []geo.Point{a, b, c}, fams, now)
	if err != nil || len(got) != 2 {
		t.Fatalf("tallies %+v %v", got, err)
	}
	ta, tb := got[0], got[1]
	if ta.Sensors != 1 || ta.Free != 1 || ta.Occupied != 0 || ta.AsOf == nil || ta.Until == nil || !slices.Equal(ta.Families, fams) {
		t.Fatalf("A %+v", ta)
	}
	if tb.Sensors != 2 || tb.Free != 0 || tb.Occupied != 1 || tb.Unknown() != 1 || tb.AsOf == nil || !tb.AsOf.After(*ta.AsOf) {
		t.Fatalf("B %+v", tb)
	}
	// each current for three hours from its reading
	if d := tb.Until.Sub(*tb.AsOf); d != 3*time.Hour || ta.Until.Sub(*ta.AsOf) != 3*time.Hour || tb.AsOf.Location() != time.UTC {
		t.Fatalf("until %v", d)
	}
	// B alone: ev1 is its bay too; none current: no reading time
	if got, err = st.ChargingBays(ctx, []geo.Point{b}, fams, now.Add(4*time.Hour)); err != nil || got[0].Sensors != 3 || got[0].AsOf != nil || got[0].Until != nil || got[0].Unknown() != 3 {
		t.Fatalf("later %+v %v", got, err)
	}
	// another family's bay, and none at all
	if got, err = st.ChargingBays(ctx, []geo.Point{a}, []string{"frankfurt_behindertenparkplaetze"}, now); err != nil || len(got) != 1 || got[0].Sensors != 1 || got[0].Families[0] != "frankfurt_behindertenparkplaetze" {
		t.Fatalf("other %+v %v", got, err)
	}
	if got, err = st.ChargingBays(ctx, []geo.Point{a}, []string{"none"}, now); err != nil || len(got) != 0 {
		t.Fatalf("none %+v %v", got, err)
	}
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "ChargingBays", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingBays(ctx, []geo.Point{a, b}, fams, now)
		return err
	})
}
