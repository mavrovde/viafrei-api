//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// exitSeed is motorwaySeed's road with a Tank- und Rastanlage between its
// junctions, and a summary row of A99 at its newest sweep and a stale one
// of A98.
func exitSeed() []string {
	return append(slices.Clone(motorwaySeed),
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, name, road_number, geom)
		 values (58, 1, 990005, '1.0', 'P', 3, 3, 'Rasthof Musterau', 'A99', 'SRID=4326;POINT(11.66 48.15)')`,
		// A sweep of another road inside the half hour the read 29 minutes on looks back.
		`select vf_test.ensure_day('public.autobahn_events', now() + interval '5 minutes')`,
		`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, extent, raw, raw_hash, source)
		 values (now() + interval '5 minutes', 'A97', 'roadworks', 'r97', 'A97 | Baustelle', 'Nord -> Süd', 'SRID=4326;POINT(11.9 48.3)'::geography, '48.3,11.9,48.31,11.9',
		         jsonb_build_object('description', jsonb_build_array('Baustelle')), decode(md5('r97'), 'hex'), 'autobahn')`,
		`insert into public.motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, sources)
		 select 'A99', now(), now() - interval '1 minute', max(observed_at), 1, 1, 0, 1, '{autobahn}'::text[] from public.autobahn_events where road = 'A99'
		 union all select 'A98', now(), now() - interval '2 hours', now() - interval '2 hours', 0, 0, 0, 0, '{autobahn}'::text[]`)
}

// An exit's read: the road's register with its service area, and the road
// operator's live half as the platform's motorway page reads it: at the
// summary row's sweep while the row is fresh (the listing and the
// warnings), none at a stale row, and without a row the tools' sweep of
// the last half hour with its counts, else the newest sweep of any road.
// A road with no register reads none; without live, no live half.
func TestMotorwayExitReadsTheRegisterAndTheLiveHalf(t *testing.T) {
	st, pdb := private(t, exitSeed()...)
	now, fresh := time.Now(), 30*time.Minute
	r, err := st.MotorwayExit(bounded(t), "A99", now, fresh, true)
	if err != nil || len(r.Register.Junctions) != 2 || !slices.Equal(r.Register.Services, []roads.ServicePoint{{Code: 990005, Name: "Rasthof Musterau", Lat: 48.15, Lon: 11.66}}) {
		t.Fatalf("register %+v %v", r.Register, err)
	}
	if s := r.Live.Summary; s == nil || s.Tick == nil || s.Closures != 1 || s.Jams != 1 || r.Live.Counts != nil {
		t.Fatalf("summary %+v", r.Live)
	}
	if len(r.Listing) == 0 || r.Live.Listed != r.Listing[0].Total || r.Live.Listed == 0 || len(r.Warnings) != 1 || !r.Warnings[0].IsJam() {
		t.Errorf("lists %+v %+v", r.Listing, r.Warnings)
	}
	if roads.ExitLiveOf(r.Live, now, fresh) != roads.ExitLiveRead {
		t.Errorf("live %+v", r.Live)
	}
	// Without live: the register only.
	if r, err = st.MotorwayExit(bounded(t), "A99", now, fresh, false); err != nil || r.Live.Summary != nil || r.Listing != nil || len(r.Register.Junctions) != 2 {
		t.Errorf("not live %+v %v", r, err)
	}
	// A stale row says nothing, and nothing was read since: no list.
	if r, err = st.MotorwayExit(bounded(t), "A99", now.Add(time.Hour), fresh, true); err != nil || r.Live.Summary != nil || r.Listing != nil || r.Warnings != nil || roads.ExitLiveOf(r.Live, now.Add(time.Hour), fresh) != roads.ExitLiveUnread {
		t.Errorf("stale %+v %v", r.Live, err)
	}
	// A road the register does not hold.
	if r, err = st.MotorwayExit(bounded(t), "A98", now, fresh, true); err != nil || len(r.Register.Junctions) != 0 || r.Live.Summary != nil {
		t.Errorf("no register %+v %v", r, err)
	}
	// Without a summary row: the tools' sweep and its counts.
	ownerExec(t, pdb, `delete from public.motorway_summary where road = 'A99'`)
	r, err = st.MotorwayExit(bounded(t), "A99", now, fresh, true)
	if err != nil || r.Live.Summary != nil || r.Live.Tick.IsZero() || roads.CountsOf(r.Live.Counts).Jams != 1 || len(r.Warnings) != 1 || len(r.Listing) == 0 {
		t.Fatalf("fallback %+v %v", r.Live, err)
	}
	// No sweep of the road in the half hour: the newest of any road.
	if r, err = st.MotorwayExit(bounded(t), "A99", now.Add(29*time.Minute), fresh, true); err != nil || !r.Live.Tick.IsZero() || r.Live.Newest == nil {
		t.Errorf("newest %+v %v", r.Live, err)
	}
	if r, err = st.MotorwayExit(bounded(t), "A99", now.Add(2*time.Hour), fresh, true); err != nil || r.Live.Newest != nil || roads.ExitLiveOf(r.Live, now, fresh) != roads.ExitLiveUnread {
		t.Errorf("none %+v %v", r.Live, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	for name, at := range map[string]time.Time{"fallback": now, "no sweep": now.Add(29 * time.Minute)} {
		failEach(t, fst, f, "MotorwayExit "+name, func(ctx context.Context, s *store.Store) error {
			r, err := s.MotorwayExit(ctx, "A99", at, fresh, true)
			return errors.Join(err, r.LiveFailed)
		})
	}
	ownerExec(t, pdb, `insert into public.motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, sources)
		 select 'A99', now(), now() - interval '1 minute', max(observed_at), 1, 1, 0, 1, '{autobahn}'::text[] from public.autobahn_events where road = 'A99'`)
	failEach(t, fst, f, "MotorwayExit summary", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayExit(ctx, "A99", now, fresh, true)
		return err
	})
	// A live read that fails because the read's own deadline passed is the
	// read's failure, not an unread live part.
	ctx, cancel := context.WithTimeout(bounded(t), 300*time.Millisecond)
	defer cancel()
	dl, _ := ctx.Deadline()
	f.armNamed("api_motorway_exit_summary")
	f.mu.Lock()
	f.onFire = func() { time.Sleep(time.Until(dl) + 50*time.Millisecond) }
	f.mu.Unlock()
	if _, err := fst.MotorwayExit(ctx, "A99", now, fresh, true); err == nil || !f.hasFired() {
		t.Errorf("an ended read: %v, fired %v", err, f.hasFired())
	}
	f.mu.Lock()
	f.onFire = nil
	f.mu.Unlock()
	f.arm(0)
}

// heldSeed is a summary row of A1 holding the page's lists the worker
// wrote beside it: one closure and one jam, in the platform's columns.
const heldSeed = `insert into public.motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, sources, page_listing, page_warnings)
values ('A1', now(), now() - interval '1 minute', now() - interval '1 minute', 1, 1, 0, 0, '{autobahn}',
  jsonb_build_array(jsonb_build_object('feed_key', 'autobahn', 'road', 'A1', 'kind', 'closure', 'ext_id', 'held1', 'title', 'A1 | Held', 'subtitle', 'Nord -> Süd',
    'extent', null, 'lat', 53.5, 'lon', 10.1, 'is_blocked', 'true', 'start_ts', null, 'description', jsonb_build_array('Sperrung'), 'observed_at', now(),
    'distance_m', null, 'segments', 1, 'total_rows', 3, 'total_closed', 2, 'near_rows', 0, 'near_closed', 0, 'feed_keys', jsonb_build_array('autobahn'), 'class_rn', '1')),
  jsonb_build_array(jsonb_build_object('road', 'A1', 'kind', 'warning', 'ext_id', 'held2', 'title', 'A1 | Stau', 'subtitle', 'Nord -> Süd',
    'abnormal_traffic_type', 'QUEUING_TRAFFIC', 'delay_s', 600, 'extent', null, 'lat', 53.5, 'lon', 10.1, 'start_ts', null, 'starts_at', null,
    'description', jsonb_build_array('Stau'), 'is_blocked', 'false', 'avg_speed', '20', 'segments', 2, 'filed_road', 'A1',
    'site_ext_ids', jsonb_build_array('held2', 'held3'), 'site_extents', jsonb_build_array(null, null), 'route_recommendation', null)))`

// heldJSON writes rows as the platform's summary worker writes them beside
// a summary row: each row's statement columns by name.
func heldJSON(t *testing.T, listing []roads.RoadStatusLiveRow, warnings []roads.MotorwayEventRow) (string, string) {
	t.Helper()
	ls := make([]map[string]any, len(listing))
	for i, r := range listing {
		ls[i] = map[string]any{"feed_key": r.Family, "road": r.Road, "kind": r.Kind, "ext_id": r.ID, "title": r.Title, "subtitle": r.Subtitle,
			"extent": r.Extent, "lat": r.Lat, "lon": r.Lon, "is_blocked": r.Blocked, "start_ts": r.Start, "description": r.Description,
			"observed_at": r.ObservedAt, "distance_m": r.DistanceM, "segments": r.Segments, "total_rows": r.Total, "total_closed": r.Closed,
			"near_rows": r.Near, "near_closed": r.NearClose, "feed_keys": r.Families, "class_rn": "1"}
	}
	ws := make([]map[string]any, len(warnings))
	for i, r := range warnings {
		var rec any
		if r.RouteRecommendations != nil {
			rec = json.RawMessage(r.RouteRecommendations)
		}
		ws[i] = map[string]any{"road": r.Road, "kind": r.Kind, "ext_id": r.ID, "title": r.Title, "subtitle": r.Subtitle,
			"abnormal_traffic_type": r.TrafficType, "delay_s": r.DelayS, "extent": r.Extent, "lat": r.Lat, "lon": r.Lon, "start_ts": r.StartText,
			"starts_at": r.StartsAt, "description": r.Description, "is_blocked": r.Blocked, "avg_speed": r.AverageKmh, "segments": r.Segments,
			"filed_road": r.FiledRoad, "site_ext_ids": r.SiteIDs, "site_extents": r.SiteExtents, "route_recommendation": rec}
	}
	a, err := json.Marshal(ls)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(ws)
	if err != nil {
		t.Fatal(err)
	}
	return string(a), string(b)
}

// A fresh summary row holding the page's lists (page_listing and
// page_warnings, which the summary worker writes beside the row at its
// sweep) is read for them, as the platform's page takes them instead of
// asking again: the same rows the statements answer at that sweep, in the
// same order; a row holding only one of them is asked again.
func TestMotorwayExitTakesTheListsHeldBesideTheSummary(t *testing.T) {
	st, pdb := private(t, exitSeed()...)
	now, fresh := time.Now(), 30*time.Minute
	asked, err := st.MotorwayExit(bounded(t), "A99", now, fresh, true)
	if err != nil || len(asked.Listing) == 0 || len(asked.Warnings) == 0 {
		t.Fatalf("asked %+v %v", asked, err)
	}
	listing, warnings := heldJSON(t, asked.Listing, asked.Warnings)
	ownerExec(t, pdb, `update public.motorway_summary set page_listing = '`+listing+`'::jsonb, page_warnings = '`+warnings+`'::jsonb where road = 'A99'`)
	held, err := st.MotorwayExit(bounded(t), "A99", now, fresh, true)
	if err != nil || !reflect.DeepEqual(held.Listing, asked.Listing) || !reflect.DeepEqual(held.Warnings, asked.Warnings) || held.Live.Listed != asked.Live.Listed {
		t.Fatalf("held %+v %+v, asked %+v %+v (%v)", held.Listing, held.Warnings, asked.Listing, asked.Warnings, err)
	}
	// The held rows are what is read, not the sweep's.
	ownerExec(t, pdb, `update public.motorway_summary set page_listing = '[]'::jsonb, page_warnings = '[]'::jsonb where road = 'A99'`)
	if r, err := st.MotorwayExit(bounded(t), "A99", now, fresh, true); err != nil || len(r.Listing) != 0 || len(r.Warnings) != 0 || r.Live.Listed != 0 {
		t.Errorf("held empty %+v %+v %v", r.Listing, r.Warnings, err)
	}
	// Only one of them held: both asked again.
	ownerExec(t, pdb, `update public.motorway_summary set page_warnings = null where road = 'A99'`)
	if r, err := st.MotorwayExit(bounded(t), "A99", now, fresh, true); err != nil || !reflect.DeepEqual(r.Listing, asked.Listing) || !reflect.DeepEqual(r.Warnings, asked.Warnings) {
		t.Errorf("half held %+v %+v %v", r.Listing, r.Warnings, err)
	}
	// The planted row of the platform's columns reads whole.
	st, pdb = private(t, append(exitSeed(), `delete from public.motorway_summary where road = 'A99'`, strings.ReplaceAll(heldSeed, "'A1'", "'A99'"))...)
	r, err := st.MotorwayExit(bounded(t), "A99", now, fresh, true)
	if err != nil || len(r.Listing) != 1 || r.Listing[0].ID != "held1" || r.Live.Listed != 3 || r.Listing[0].Closed != 2 || !slices.Equal(r.Listing[0].Families, []string{"autobahn"}) ||
		len(r.Warnings) != 1 || !r.Warnings[0].IsJam() || !slices.Equal(r.Warnings[0].SiteIDs, []string{"held2", "held3"}) || r.Warnings[0].Segments != 2 {
		t.Fatalf("planted %+v %+v %v", r.Listing, r.Warnings, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayExit held", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayExit(ctx, "A99", now, fresh, true)
		return err
	})
}
