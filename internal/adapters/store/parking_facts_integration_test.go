//go:build integration

package store_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestEveryParkingListReadsTheFacts: a site of each table with its hours,
// address, spaces and the times of its record, by every statement that lists
// sites: the circle, the list with a filter, the split by licence, and a
// motorway's in both orders. Of the SID's own site nothing is stated (#111, K5).
func TestEveryParkingListReadsTheFacts(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	const (
		stated  = `'{"opening_hours": "24/7"}'::jsonb, 7, `
		address = `st_setsrid(st_makepoint(-15, 73), 4326)::geography, p.attribution_id, '{"text": "Am Markt"}'::jsonb, 30, '2026-12-01T00:00Z'::timestamptz, '2026-12-30T00:00Z'::timestamptz, now(), now()`
		columns = `geom, attribution_id, address, capacity_total, provider_updated_at, last_seen_at, first_seen_at, updated_at`
		moved   = `fee = 'yes', price_text = '2 €', website = 'https://example.org/', facts = '{"max_stay_min": 90}'`
		shared  = `opening = '{"opening_hours": "24/7"}', capacity_disabled = 7, address = '{"text": "Am Markt"}', capacity_total = 30,
		           provider_updated_at = '2026-12-01T00:00Z', last_seen_at = '2026-12-30T00:00Z', ` + moved
		from = ` from public.parking_facilities p where p.id = 1`
	)
	st, cp := private(t,
		`insert into public.parking_facilities (id, source_feed, external_id, kind, name, road, facilities, facilities_source, opening, capacity_disabled, `+columns+`) overriding system value
		 select 970301, p.source_feed, 'facts-1', 'car_park', 'Eigen', 'A94', '{toilet}', 'publisher', `+stated+address+from,
		`update public.parking_facilities set `+moved+` where id = 970301`,
		`insert into vf_seed.parking_facility (facility_id, name, parking_kind, location, acceptance_required, source_ref, origin_key, recorded_at, changed_at)
		 select v.id, 'Geteilt', 'park_and_ride', st_setsrid(st_makepoint(-15, 73), 4326), false, p.source_feed, 'facts-' || v.id, now(), now()
		   from public.parking_facilities p, (values ('bysa:970302'), ('odbl:970303')) v(id) where p.id = 1`,
		`update public.parking_facilities_bysa set `+shared+` where id = 970302`, `update public.parking_facilities_odbl set `+shared+` where id = 970303`,
		`insert into public.parking_facilities_sid (id, source_feed, external_id, kind, name, `+columns+`)
		 values (970304, 'truckpark_sid_static', 'facts-4', 'truck', 'Sid', st_setsrid(st_makepoint(-15, 73), 4326)::geography, 'toll_collect_sid', '{"street": "Am Markt"}',
		         30, '2026-12-01T00:00Z', '2026-12-30T00:00Z', now(), now())`)
	var family string
	ownerOf(t, cp, `select source_feed from public.parking_facilities where id = 1`, &family)
	fams, at := []string{family, "truckpark_sid_static"}, geo.Point{Lat: 73, Lon: -15}
	want := map[string]string{"p:970301": "24/7 7", "bysa:970302": "24/7 7", "odbl:970303": "24/7 7", "sid:970304": "- -"}
	for name, c := range map[string]struct {
		q     parking.Query
		sites int
	}{
		"circle":        {parking.Query{At: at, RadiusM: 100, Limit: 10}, 4},
		"filtered":      {parking.Query{At: at, RadiusM: 100, Limit: 10, Amenities: []string{"toilet"}}, 1},
		"own":           {parking.Query{At: at, RadiusM: 100, Limit: 10, Tables: parking.TablesOwn}, 2},
		"share-alike":   {parking.Query{At: at, RadiusM: 100, Limit: 10, Tables: parking.TablesShareAlike}, 2},
		"road":          {parking.Query{Road: "A94", Limit: 10}, 1},
		"road, nearest": {parking.Query{Road: "A94", Limit: 10, Nearest: true}, 1},
		"road, sites":   {parking.Query{Road: "A94", Limit: 10, Nearest: true, SitesOnly: true}, 1},
	} {
		got, _, _, err := st.ParkingNear(bounded(t), c.q, fams, fams, time.Now())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		read := 0
		for _, s := range got {
			if want[s.ID] == "" {
				continue
			}
			read++
			f, facts := s.Facts, "- -"
			if s.ID == "sid:970304" {
				if !reflect.DeepEqual(f, parking.Facts{}) {
					t.Errorf("%s: the SID's own site states %+v", name, f)
				}
				continue
			}
			if f.Hours != nil {
				facts = fmt.Sprint(f.Hours.Text, " ", *f.CapacityDisabled)
			}
			if facts != want[s.ID] || f.Address == nil || *f.Address.Text != "Am Markt" || *f.CapacityTotal != 30 ||
				!*f.Fee.Charged || *f.Fee.Text != "2 €" || *f.Website != "https://example.org/" || *f.MaxStay.Minutes != 90 ||
				f.UpdatedAt.UTC().Day() != 1 || f.ReadAt.UTC().Day() != 30 {
				t.Errorf("%s, %s: %s %+v", name, s.ID, facts, f)
			}
		}
		if read != c.sites {
			t.Errorf("%s: %d sites, want %d", name, read, c.sites)
		}
	}
}
