//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestRoadSnapshotTTL: the motorway list and the parking along a motorway
// answer a road's length, Länder and line from the road snapshot as the
// road view states them, with db.road_snapshot_ttl 0s (read on every
// request, so a closed pool fails them) as with the default.
func TestRoadSnapshotTTL(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	var (
		ref, state string
		km         *float64
	)
	owner(t, `select road_ref, coalesce(states[1], ''), length_km::float8 from contract.road
order by states is null, length_km is null, road_ref limit 1`, &ref, &state, &km)
	listed := families(t, seeded(t), "parking")
	for _, extra := range [][]string{{"VFAPI_DB_ROAD_SNAPSHOT_TTL=0s"}, nil} {
		st, err := store.Open(bounded(t), readerConfig(t, extra...))
		if err != nil {
			t.Fatal(err)
		}
		if extra == nil {
			// The background read: the junction Länder answer from it. It
			// reads cold, under the keeper's own timeout, as the server
			// warms it: under the test's bound it spent it under load.
			if err := st.WarmRoads(lapped(t)); err != nil {
				t.Fatal(err)
			}
		}
		// Every Land's roads equal the view's: its Länder or a junction's.
		var lands []string
		owner(t, `select coalesce(array_agg(distinct s order by s), '{}') from (
  select unnest(states) s from contract.road union select state_code from contract.junction where state_code is not null) l`, &lands)
		for _, land := range lands {
			// A leaf of its own each: the live junction test is one Land's
			// read of every junction (TST-012).
			t.Run(fmt.Sprintf("%v %s", extra, land), func(t *testing.T) {
				ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{State: land, Limit: 500}, nil, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				var got, want []string
				for _, m := range ms {
					got = append(got, m.Road)
				}
				owner(t, `select coalesce(array_agg(road_ref order by length(road_ref), road_ref), '{}') from contract.road r
where r.display_class <> 'withhold' and r.audience = 'public' and ('`+land+`' = any(r.states)
  or exists (select 1 from contract.junction j where j.road_ref = r.road_ref and j.state_code = '`+land+`'))`, &want)
				if !slices.Equal(got, want) {
					t.Fatalf("the roads in %s: %v, the view's %v", land, got, want)
				}
			})
		}
		// Each read below is held to its own bound (TST-012): the per-road
		// reads under one clock ran out under load. ctx bounds the reads
		// that must fail.
		ctx := bounded(t)
		ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{State: state, Limit: 500}, nil, time.Now())
		i := slices.IndexFunc(ms, func(m roads.Motorway) bool { return m.Road == ref })
		if err != nil || i < 0 || (km == nil) != (ms[i].LengthKm == nil) || (km != nil && *ms[i].LengthKm != *km) ||
			ms[i].States == nil || (state != "" && !slices.Contains(ms[i].States, state)) {
			t.Fatalf("%v: %s in %s: %+v %v", extra, ref, state, ms, err)
		}
		// Every road's length and Länder, and one road's exits with their
		// Länder, equal the views' own, as JSON (parity leaves the length
		// out of its comparison).
		all, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 500}, nil, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var gotShapes, wantShapes string
		gotJSON, _ := json.Marshal(func() (o []any) {
			for _, m := range all {
				o = append(o, []any{m.Road, m.LengthKm, m.States})
			}
			return o
		}())
		gotShapes = string(gotJSON)
		owner(t, `select coalesce(json_agg(json_build_array(road_ref, length_km::float8, coalesce(states, '{}')) order by length(road_ref), road_ref), '[]')::text
from contract.road`, &wantShapes)
		if gotShapes != canonical(t, wantShapes) {
			t.Fatalf("%v: the list's shapes %s, the view's %s", extra, gotShapes, wantShapes)
		}
		one, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Road: ref, Limit: 1}, nil, time.Now())
		if err != nil || len(one) != 1 {
			t.Fatalf("%v: %s: %v %v", extra, ref, one, err)
		}
		var gotExits, wantExits string
		exits := map[string]*string{}
		for _, j := range one[0].Exits {
			exits[j.ID] = j.State
		}
		b, _ := json.Marshal(exits)
		gotExits = string(b)
		owner(t, `select coalesce(json_object_agg(junction_id, state_code), '{}')::text from contract.junction where road_ref = '`+strings.ReplaceAll(ref, "'", "''")+`'`, &wantExits)
		if gotExits != canonical(t, wantExits) {
			t.Fatalf("%v: %s's exits %s, the view's %s", extra, ref, gotExits, wantExits)
		}
		// Every road with its exits (with_exits): each road's as it is
		// answered alone, with their Länder.
		every, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 500, WithExits: true}, nil, time.Now())
		if err != nil || len(every) != len(all) {
			t.Fatalf("%v: with exits: %d roads of %d, %v", extra, len(every), len(all), err)
		}
		listedExits := 0
		for _, m := range every {
			alone, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Road: m.Road, Limit: 1}, nil, time.Now())
			if err != nil || len(alone) != 1 || m.Exits == nil {
				t.Fatalf("%v: %s alone: %v %v", extra, m.Road, alone, err)
			}
			got, _ := json.Marshal(m.Exits)
			want, _ := json.Marshal(append([]roads.Junction{}, alone[0].Exits...))
			if string(got) != string(want) {
				t.Fatalf("%v: %s's exits with every road %s, alone %s", extra, m.Road, got, want)
			}
			listedExits += len(m.Exits)
		}
		if listedExits == 0 {
			t.Fatalf("%v: no exit listed", extra)
		}
		if _, _, _, err := st.ParkingNear(bounded(t), parking.Query{Road: ref, Limit: 5}, listed, listed, time.Now()); err != nil {
			t.Fatalf("%v: the parking along %s: %v", extra, ref, err)
		}
		st.Close()
		if extra == nil {
			// The shapes answer from the snapshot; a road not asked yet has
			// no junction snapshot to answer.
			if _, _, _, err := st.Motorways(ctx, roads.CatalogueQuery{Road: "not asked", Limit: 1}, nil, time.Now()); err == nil {
				t.Fatal("the exits of a road not asked read no junction Länder from a closed pool")
			}
			continue
		}
		if _, _, _, err := st.Motorways(ctx, roads.CatalogueQuery{Limit: 5}, nil, time.Now()); err == nil {
			t.Fatal("the list read no road shapes from a closed pool")
		}
		if _, _, _, err := st.Motorways(ctx, roads.CatalogueQuery{Road: ref, Limit: 1}, nil, time.Now()); err == nil {
			t.Fatal("the exits read no junction Länder from a closed pool")
		}
		if _, _, _, err := st.ParkingNear(ctx, parking.Query{Road: ref, Limit: 5}, listed, listed, time.Now()); err == nil {
			t.Fatal("the parking read no road shapes from a closed pool")
		}
		if _, err := st.ParkingRoadScope(ctx, parking.Query{Road: ref}, listed, listed, nil, time.Now()); err == nil {
			t.Fatal("the parking scope read no road shapes from a closed pool")
		}
	}
}

// TestColdRoadListServesLiveDuringTheJunctionRead: on a pod whose snapshot
// is empty, the background read holds the road shapes once its shape read
// is done; the junction read, road by road, is no flight a request waits
// for. While it is held part-way, a road's exits and a Land's list answer
// live, inside their own read, as the views state them.
func TestColdRoadListServesLiveDuringTheJunctionRead(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	var ref, state string
	owner(t, `select j.road_ref, j.state_code from contract.junction j where j.state_code is not null
order by j.road_ref, j.junction_id limit 1`, &ref, &state)
	st := openStore(t, bounded(t))
	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	st.HoldJunctionRead(func() {
		once.Do(func() { close(held) })
		<-release
	})
	warmed := make(chan error, 1)
	go func() { warmed <- st.WarmRoads(context.Background()) }()
	<-held
	// A request that waited for the junction read would wait for release;
	// its deadline is well short of the test's bound.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	one, _, _, err := st.Motorways(store.WithTest(ctx, t), roads.CatalogueQuery{Road: ref, Limit: 1}, nil, time.Now())
	if err != nil || len(one) != 1 {
		t.Fatalf("%s during the junction read: %v %v", ref, one, err)
	}
	exits := map[string]*string{}
	for _, j := range one[0].Exits {
		exits[j.ID] = j.State
	}
	b, _ := json.Marshal(exits)
	var wantExits string
	owner(t, `select coalesce(json_object_agg(junction_id, state_code), '{}')::text from contract.junction where road_ref = '`+strings.ReplaceAll(ref, "'", "''")+`'`, &wantExits)
	if string(b) != canonical(t, wantExits) {
		t.Fatalf("%s's exits during the junction read %s, the view's %s", ref, b, wantExits)
	}
	ms, _, _, err := st.Motorways(ctx, roads.CatalogueQuery{State: state, Limit: 500}, nil, time.Now())
	if err != nil || !slices.ContainsFunc(ms, func(m roads.Motorway) bool { return m.Road == ref }) {
		t.Fatalf("the roads in %s during the junction read: %v %v", state, ms, err)
	}
	close(release)
	if err := <-warmed; err != nil {
		t.Fatalf("the junction read after release: %v", err)
	}
}

// canonical is the JSON text s as encoding/json writes it.
func canonical(t *testing.T, s string) string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The motorway catalogue counts the families of the situations in force on
// any road of the register, whatever the query keeps (a Land, one road, no
// road at all), as the frozen families statement read them on its own (its
// register amended to the location-code list's roads too, viafrei-api#357;
// TestMotorwaysListTheRoadsOnlyTheLocationListHolds counts a family on one).
func TestMotorwaysCountTheFamiliesOfEveryRoad(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	ctx := bounded(t)
	now := time.Now()
	var fams []string
	var ref string
	owner(t, `select coalesce(array_agg(distinct source_ref order by source_ref), '{}') from contract.traffic_event`, &fams)
	owner(t, `select road_ref from contract.road order by road_ref limit 1`, &ref)
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var want []string
	if err := conn.QueryRow(ctx, store.LegacyMotorwayFamilies(), fams, now).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 {
		t.Fatal("no family is counted on the fixture: the case proves nothing")
	}
	st := seeded(t)
	for _, q := range []roads.CatalogueQuery{{Limit: 500}, {Limit: 1}, {Road: ref, Limit: 1}, {Road: "A0", Limit: 1}, {State: "not a Land", Limit: 5}} {
		ms, counted, _, err := st.Motorways(ctx, q, fams, now)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		if !slices.Equal(counted, want) {
			t.Errorf("%+v: %d roads, families counted %q, want %q", q, len(ms), counted, want)
		}
	}
	// No family asked: none is counted, and the roads are still listed.
	ms, counted, _, err := st.Motorways(ctx, roads.CatalogueQuery{Limit: 500}, nil, now)
	if err != nil || len(counted) != 0 || len(ms) == 0 {
		t.Fatalf("no family: %d roads, %q, %v", len(ms), counted, err)
	}
}

// A situation in force on a road the register does not hold, of a family no
// register road carries (its other situations are withdrawn), is counted by
// neither the catalogue nor the frozen families statement.
func TestMotorwaysNeverCountASituationOffTheRegister(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	now := time.Now()
	var fams []string
	owner(t, `select coalesce(array_agg(distinct source_ref order by source_ref), '{}') from contract.traffic_event`, &fams)
	var want []string
	var lone string
	owner(t, `select source_ref from contract.traffic_event where event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`, &lone)
	planted, pdb := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, headline, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select '`+fixtures.PlantedEvent("ev-off-register")+`', 'jam', 'A9999', 'motorway', e.location, now() - interval '1 hour', 'AbnormalTraffic', e.source_ref,
    'ev-off-register', now(), now(), now()
  from contract.traffic_event e
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`,
		`update public.road_events set closed_at = now() - interval '2 hours' where feed_key = '`+lone+`' and road_number is distinct from 'A9999'`)
	// The read's bound starts after the private copy is made: the copy's
	// setup is no part of the read it bounds.
	ctx := bounded(t)
	pc, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close(context.WithoutCancel(ctx)) }()
	off := append(slices.Clone(fams), lone)
	var inForce int
	if err := pc.QueryRow(ctx, `select count(*) from contract.traffic_event where source_ref = '`+lone+`'
	   and road_ref = 'A9999' and withdrawn_at is null and valid_from <= $1 and (valid_to is null or valid_to > $1)`, now).Scan(&inForce); err != nil || inForce != 1 {
		t.Fatalf("the planted situation is not in force: %d, %v", inForce, err)
	}
	if err := pc.QueryRow(ctx, store.LegacyMotorwayFamilies(), off, now).Scan(&want); err != nil {
		t.Fatal(err)
	}
	if _, counted, _, err := planted.Motorways(ctx, roads.CatalogueQuery{Limit: 500}, off, now); err != nil || slices.Contains(counted, lone) || !slices.Equal(counted, want) {
		t.Fatalf("off the register: families counted %q, want %q (%v)", counted, want, err)
	}
}

// The motorway catalogue lists the platform's whole register: a motorway the
// location-code list holds and Autobahn GmbH's road list does not (on prod the
// A280) is listed with its junctions, as the site's motorway index and sitemap
// list it (viafrei-api#357); the roads of Autobahn GmbH's list stay listed.
// Its family is the location-code list's, never Autobahn GmbH's, and a
// situation in force on it is counted with its family, also when no road of
// Autobahn GmbH's list carries that family.
func TestMotorwaysListTheRoadsOnlyTheLocationListHolds(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	var fams, gmbh []string
	owner(t, `select coalesce(array_agg(distinct source_ref order by source_ref), '{}') from contract.traffic_event`, &fams)
	owner(t, `select coalesce(array_agg(road order by road), '{}') from public.autobahn_roads where road ~ '^A[1-9][0-9]{0,2}$'`, &gmbh)
	if slices.Contains(gmbh, "A88") {
		t.Fatal("the fixture's Autobahn GmbH list holds the A88: the case proves nothing")
	}
	var lone string
	owner(t, `select source_ref from contract.traffic_event where event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`, &lone)
	st, pdb := private(t,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values `+
			strings.Join([]string{exitPoint("A88", "3", "880001", "'1'", "Eins", "12.00"), exitPoint("A88", "3", "880002", "'2'", "Zwei", "12.10")}, ", "),
		`insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, location, valid_from, headline, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select '`+fixtures.PlantedEvent("ev-lcl-only")+`', 'jam', 'A88', 'motorway', e.location, now() - interval '1 hour', 'AbnormalTraffic', e.source_ref,
    'ev-lcl-only', now(), now(), now()
  from contract.traffic_event e
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`,
		`update public.road_events set closed_at = now() - interval '2 hours' where feed_key = '`+lone+`' and road_number is distinct from 'A88'`)
	ctx := bounded(t)
	pc, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close(context.WithoutCancel(ctx)) }()
	now := time.Now()
	var onGmbh int
	if err := pc.QueryRow(ctx, `select count(*) from contract.traffic_event e join public.autobahn_roads a on a.road = e.road_ref
	   where e.source_ref = $1 and e.withdrawn_at is null and e.valid_from <= $2 and (e.valid_to is null or e.valid_to > $2)`, lone, now).Scan(&onGmbh); err != nil || onGmbh != 0 {
		t.Fatalf("the family %s is still in force on an Autobahn GmbH road (%d, %v): the case proves nothing", lone, onGmbh, err)
	}
	off := append(slices.Clone(fams), lone)
	ms, counted, _, err := st.Motorways(ctx, roads.CatalogueQuery{Limit: 200}, off, now)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]roads.Motorway{}
	for _, m := range ms {
		listed[m.Road] = m
	}
	if m, ok := listed["A88"]; !ok || m.Junctions != 2 || !slices.Equal(m.Registers, []string{"bast_lcl"}) ||
		m.Family != "bast_lcl" || m.Situations != 1 || !slices.Equal(m.Sources, []string{lone}) {
		t.Errorf("the location list's A88: listed %v, %+v", ok, m)
	}
	if !slices.Contains(counted, lone) {
		t.Errorf("the A88's family %s is not counted: %q", lone, counted)
	}
	for _, r := range gmbh {
		if m := listed[r]; m.Family != roads.MotorwayFamily {
			t.Errorf("Autobahn GmbH's %s has family %q", r, m.Family)
		}
	}
	for _, r := range gmbh {
		if _, ok := listed[r]; !ok {
			t.Errorf("Autobahn GmbH's %s is no longer listed", r)
		}
	}
}

// A junction read that fails after the shapes are read fails the warm read
// with its error and holds no road Länder: the request's context ends between
// the shape read and the first road's junction read.
func TestAJunctionReadThatFailsFailsTheWarmRead(t *testing.T) {
	st := openStore(t, bounded(t))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st.HoldJunctionRead(cancel)
	err := st.WarmRoads(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("the warm read after a failed junction read: %v, want context.Canceled", err)
	}
	if st.RoadLandsHeld() {
		t.Fatal("the road Länder are held after a failed junction read")
	}
}
