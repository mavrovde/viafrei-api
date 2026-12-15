package store

import (
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// TestTheStatusMemoAnswersASetWithinItsTTL: a family set read is answered
// from the memo until ttl has passed since its read, then read again; ttl 0
// keeps nothing; a set is its families in the order asked.
func TestTheStatusMemoAnswersASetWithinItsTTL(t *testing.T) {
	at := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	m := statusMemo[int]{ttl: 2 * time.Second}
	if _, ok := m.get("a", at); ok {
		t.Fatal("an empty memo answered")
	}
	m.put("a", at, 1)
	for _, c := range []struct {
		after time.Duration
		ok    bool
	}{{0, true}, {2*time.Second - time.Nanosecond, true}, {2 * time.Second, false}, {3 * time.Second, false}} {
		v, ok := m.get("a", at.Add(c.after))
		if ok != c.ok || (ok && v != 1) {
			t.Errorf("%v after its read: %d, %v; want kept %v", c.after, v, ok, c.ok)
		}
	}
	if _, ok := m.get("b", at); ok {
		t.Error("a set never read answered")
	}
	if memoKey([]string{"a", "b"}) == memoKey([]string{"ab"}) || memoKey([]string{"a", "b"}) == memoKey([]string{"b", "a"}) {
		t.Error("two family sets share a key")
	}
	off := statusMemo[int]{}
	off.put("a", at, 1)
	if _, ok := off.get("a", at); ok || off.size() != 0 {
		t.Error("ttl 0 kept a read")
	}
}

// TestTheStatusMemoDropsReadsOlderThanItsTTL: keeping a read drops every
// read older than ttl, so the memo holds only the sets asked within ttl.
func TestTheStatusMemoDropsReadsOlderThanItsTTL(t *testing.T) {
	at := time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)
	m := statusMemo[int]{ttl: time.Second}
	m.put("a", at, 1)
	m.put("b", at.Add(500*time.Millisecond), 2)
	m.put("c", at.Add(time.Second), 3)
	if got := m.size(); got != 2 {
		t.Errorf("%d reads kept, want 2 (b and c)", got)
	}
	if v, ok := m.get("b", at.Add(time.Second)); !ok || v != 2 {
		t.Errorf("b: %d, %v", v, ok)
	}
}

// TestTheStoreKeepsTheStatusForTheSetting: both memos take
// db.provenance_status_ttl.
func TestTheStoreKeepsTheStatusForTheSetting(t *testing.T) {
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_PROVENANCE_STATUS_TTL=4s"}})
	if err != nil {
		t.Fatal(err)
	}
	s := New(nil, cfg)
	if s.freshMemo.ttl != 4*time.Second || s.sourcesMemo.ttl != 4*time.Second || s.ProvenanceStatus() != 4*time.Second {
		t.Errorf("ttl %v and %v, want 4s", s.freshMemo.ttl, s.sourcesMemo.ttl)
	}
}

// TestEachBranchKeepsOnlyTheRowsNearTheJunctions: the crossing lamp's
// motorway and traffic message branches each keep only the rows within the
// widened reach of the junctions asked, once each, besides the roads asked.
func TestEachBranchKeepsOnlyTheRowsNearTheJunctions(t *testing.T) {
	got := trafficEventsNearJunctions("$99", "$2::timestamptz", "$98", "$97")
	for _, want := range []string{
		"and n.at = e.observed_at\n   and st_dwithin((select st_collect(nj.geom::geometry)::geography from tmc_locations nj\n                     where nj.cid = 58 and nj.tabcd = 1 and nj.lcd = any($98)),\n                    st_pointonsurface(e.geom::geometry)::geometry(Point,4326)::geography, 1.01 * $97)",
		"= any($99)\n    and st_dwithin((select st_collect(nj.geom::geometry)::geography from tmc_locations nj\n                     where nj.cid = 58 and nj.tabcd = 1 and nj.lcd = any($98)),\n                    st_pointonsurface(e.geom)::geometry(Point,4326)::geography, 1.01 * $97))",
		"upper(replace(s.road, ' ', '')) = any($99)) x",
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("no filter %q", want)
		}
	}
	if !strings.Contains(crossingMessages.SQL, "nj.lcd = any(((select $4::int4[])::int4[])::int4[])") {
		t.Error("the crossing lamp does not keep the rows near its junctions")
	}
}

// TestOnlyTheMunicipalityIsBoundByTheNearestPlace: the municipality branch
// of the nearest place is bounded by the nearest place's point
// (nearestPointBound); the district and state branches read their few rows
// by kind.
func TestOnlyTheMunicipalityIsBoundByTheNearestPlace(t *testing.T) {
	if strings.Count(nearestPlace.SQL, "least((select $4::float8), (select 1.01 * (st_pointonsurface(b.geom::geometry)::geography <-> ") != 1 ||
		strings.Count(nearestPlace.SQL, "where b.kind = 'city' and b.closed_at is null and b.geom is not null and b.source_id = any((select $5::text[])::text[])") != 1 {
		t.Errorf("the municipality branch is not bounded by the nearest place:\n%s", nearestPlace.SQL)
	}
}

// TestEachRoadReadNarrowsByTheRoadKey: each read of a road's situations and
// lamp keeps the canonical comparison and adds the road key's, so a
// traffic message is read through the key's index.
func TestEachRoadReadNarrowsByTheRoadKey(t *testing.T) {
	for _, c := range []struct {
		st  stmt
		key string
	}{
		{messagesOnRoad, roadKeyIs("e.road_ref", "((select $3::text)::text)")},
		{messagesOnRoadStretch, roadKeyIs("e.road_ref", "((select $3::text)::text)")},
		{situationsOnRoad, roadKeyIs("e.road_ref", "((select $8::text)::text)")},
		{situationsOnRoadStretch, roadKeyIs("e.road_ref", "((select $8::text)::text)")},
		{roadLampMessages, "road_ref_key(e.road_ref) = any(array(select road_ref_key(k.r) from unnest("},
	} {
		if !strings.Contains(c.st.SQL, c.key) || !strings.Contains(c.st.SQL, "upper(replace(e.road_ref, ' ', ''))") {
			t.Errorf("%s does not narrow by the road key %q", c.st.Name, c.key)
		}
	}
}
