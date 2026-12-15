//go:build integration

package store_test

import (
	"strings"
	"testing"
)

// The platform's tables the national and board statements read, which the
// tests here plant and read directly.

// The parking tables the national parking statement reads its capacities
// from (parkingCapacities): the national test plants and sums them here.
var parkingTables = []string{"parking_facilities", "parking_facilities_bysa", "parking_facilities_odbl", "parking_facilities_sid"}

// plantParkingCapacities gives every second site of each parking table a
// capacity, lorry spaces and spaces in all, until the test ends: the
// fixture states none, so a sum of it would be of nothing. Only the sites
// it gave one lose it again.
func plantParkingCapacities(t *testing.T) {
	t.Helper()
	for _, table := range parkingTables {
		var ids []int64
		owner(t, `with u as (update `+table+` set capacity_total = 10 + id % 7, capacity_truck = id % 5
  where id % 2 = 0 and capacity_total is null and capacity_truck is null returning id)
select coalesce(array_agg(u.id), '{}') from u`, &ids)
		if len(ids) == 0 && table == parkingTables[0] {
			t.Fatalf("no %s to give a capacity", table)
		}
		t.Cleanup(func() {
			change(t, `update `+table+` set capacity_total = null, capacity_truck = null where id = any($1)`, ids)
		})
	}
}

// autobahnSiteKeys are the Autobahn GmbH situations' site keys by event id
// ("autobahn:" and the item's key), of each item's newest row: the key its
// writer stored, else the database's key of its payload.
func autobahnSiteKeys(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	owner(t, `select coalesce(jsonb_object_agg('autobahn:' || a.ext_id, coalesce(a.derived_site_key,
    md5(autobahn_site_key(a.road, a.kind, a.ext_id, a.title, a.subtitle, a.extent, a.abnormal_traffic_type, a.delay_s, r.raw, s.starts_at, s.future)::text)::uuid)), '{}')
from (select distinct on (ext_id) * from autobahn_events order by ext_id, observed_at desc) a
cross join lateral (select autobahn_raw_resolve(a.raw, a.raw_hash, a.ext_id, a.observed_at) raw) r
cross join lateral autobahn_starts_at(r.raw) s`, &out)
	return out
}

// ownParkingFamilies are the families with a site in the platform's own
// parking table, the one the national picture counts.
func ownParkingFamilies(t *testing.T) []string {
	t.Helper()
	var out []string
	owner(t, `select coalesce(array_agg(distinct source_feed), '{}') from parking_facilities where deleted_at is null`, &out)
	return out
}

// parkingSpaces sums the spaces of the open, located, unrestricted sites of
// the platform's own parking table, the one the national picture counts:
// lorry spaces for lorry parking, else spaces in all.
func parkingSpaces(t *testing.T) int {
	t.Helper()
	var n int
	owner(t, `select coalesce(sum(case when p.kind = 'truck' then p.capacity_truck else p.capacity_total end), 0)::int
from (select kind, capacity_total, capacity_truck, closed_at, confidentiality, geom from parking_facilities where deleted_at is null) p
where p.closed_at is null and p.geom is not null and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction'`, &n)
	return n
}

// registerName is the page slug and name DB's station register holds for
// the stop place id: the open station with a page whose IFOPT is the id's
// DHID, the StaDa row first; empty when none.
func registerName(t *testing.T, id string) (slug, name string) {
	t.Helper()
	owner(t, `select coalesce(max(x.slug), ''), coalesce(max(x.name), '') from (
  select (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) slug, s.name
  from db_stations s
  where s.closed_at is null and s.ifopt = substring(regexp_replace('`+id+`', '^[0-9]+:', ''), '^(?:dhid:)?([a-z]{2}:[0-9]{5}:[0-9]+)')
    and exists (select 1 from station_slugs g where g.station_no = s.station_no)
  order by (s.source_id = 'db_stada') desc, s.station_no limit 1) x`, &slug, &name)
	return slug, name
}

// registerAt gives the fixture's register stations the DHID of the stop
// place id, until the test ends.
func registerAt(t *testing.T, id string) {
	t.Helper()
	var was []string
	owner(t, `select coalesce(array_agg(station_no || '=' || coalesce(ifopt, '')), '{}') from db_stations`, &was)
	if change(t, `update db_stations set ifopt = substring(regexp_replace($1::text, '^[0-9]+:', ''), '^(?:dhid:)?([a-z]{2}:[0-9]{5}:[0-9]+)')`, id) == 0 {
		t.Fatal("the fixture holds no register station")
	}
	t.Cleanup(func() {
		for _, w := range was {
			no, ifopt, _ := strings.Cut(w, "=")
			change(t, `update db_stations set ifopt = nullif($2::text, '') where station_no = $1`, no, ifopt)
		}
	})
}
