//go:build integration

package store_test

import "testing"

// The parking tables the national parking statement reads its capacities
// from (parkingCapacities): the national test plants and sums them here.
var parkingTables = []string{"parking_facilities", "parking_facilities_bysa", "parking_facilities_odbl", "parking_facilities_sid"}

// plantParkingCapacities gives every second site of each parking table a
// capacity, lorry spaces and spaces in all, until the test ends: the
// fixture states none, so a sum of it would be of nothing.
func plantParkingCapacities(t *testing.T) {
	t.Helper()
	for _, table := range parkingTables {
		if n := change(t, `update `+table+` set capacity_total = 10 + id % 7, capacity_truck = id % 5 where id % 2 = 0 and capacity_total is null and capacity_truck is null`); n == 0 && table == parkingTables[0] {
			t.Fatalf("no %s to give a capacity", table)
		}
		t.Cleanup(func() {
			change(t, `update `+table+` set capacity_total = null, capacity_truck = null where id % 2 = 0`)
		})
	}
}

// parkingSpaces sums the spaces of the open, located, unrestricted sites of
// every parking table: lorry spaces for lorry parking, else spaces in all.
func parkingSpaces(t *testing.T) int {
	t.Helper()
	var n int
	owner(t, `select coalesce(sum(case when p.kind = 'truck' then p.capacity_truck else p.capacity_total end), 0)::int
from (select kind, capacity_total, capacity_truck, closed_at, confidentiality, geom from parking_facilities where deleted_at is null
      union all select kind, capacity_total, capacity_truck, closed_at, confidentiality, geom from parking_facilities_bysa
      union all select kind, capacity_total, capacity_truck, closed_at, confidentiality, geom from parking_facilities_odbl
      union all select kind, capacity_total, capacity_truck, closed_at, confidentiality, geom from parking_facilities_sid) p
where p.closed_at is null and p.geom is not null and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction'`, &n)
	return n
}
