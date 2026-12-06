//go:build integration

package store_test

import (
	"context"
	"slices"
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
		 values (58, 1, 990005, '1.0', 'P', 3, 3, 'Rasthof Haar', 'A99', 'SRID=4326;POINT(11.66 48.15)')`,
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
	if err != nil || len(r.Register.Junctions) != 2 || !slices.Equal(r.Register.Services, []roads.ServicePoint{{Code: 990005, Name: "Rasthof Haar", Lat: 48.15, Lon: 11.66}}) {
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
	// A stale row lists nothing.
	if r, err = st.MotorwayExit(bounded(t), "A99", now.Add(time.Hour), fresh, true); err != nil || r.Live.Summary == nil || r.Listing != nil || r.Warnings != nil {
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
			_, err := s.MotorwayExit(ctx, "A99", at, fresh, true)
			return err
		})
	}
	ownerExec(t, pdb, `insert into public.motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, sources)
		 select 'A99', now(), now() - interval '1 minute', max(observed_at), 1, 1, 0, 1, '{autobahn}'::text[] from public.autobahn_events where road = 'A99'`)
	failEach(t, fst, f, "MotorwayExit summary", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayExit(ctx, "A99", now, fresh, true)
		return err
	})
}
