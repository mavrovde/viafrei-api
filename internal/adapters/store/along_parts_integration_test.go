//go:build integration

package store_test

import (
	"context"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// webcamsSeed is four Hamburg-style cameras about A101's junction
// Sausneskamp: one at it, one about 500 m off, one closed, one 5 km off;
// the camera list checked now.
var webcamsSeed = []string{
	`insert into public.hh_cameras (camera_id, location_label, note, geom, first_seen_at, last_seen_at, source_feed, source_publisher, closed_at)
	 values ('at', 'A101 Sausneskamp', null, st_setsrid(st_makepoint(12.273215, 50.840925), 4326), now(), now(), 'hh_verkehrskameras', 'Hamburg', null),
	        ('off', 'A101 Brücke', null, st_setsrid(st_makepoint(12.273215, 50.845425), 4326), now(), now(), 'hh_verkehrskameras', 'Hamburg', null),
	        ('shut', 'A101 alt', null, st_setsrid(st_makepoint(12.273215, 50.840925), 4326), now(), now(), 'hh_verkehrskameras', 'Hamburg', now()),
	        ('far', 'A101 fern', null, st_setsrid(st_makepoint(12.273215, 50.885925), 4326), now(), now(), 'hh_verkehrskameras', 'Hamburg', null)`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select 'hh_verkehrskameras', 'p', 'k', (select licence_id from public.feed_catalog limit 1), 3600
	 on conflict (feed_key) do update set cadence_s = 3600, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'hh_verkehrskameras', now(), now())
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
}

// cams is the source of the cameras.
var cams = []string{"hh_verkehrskameras"}

// The webcams along the motorway: the open cameras within a kilometre of
// its line, nearest first, the camera list's check and the road's
// junctions; a road with no line reads none but the check; every
// statement's fault fails the read.
func TestMotorwayWebcamsReadTheCorridor(t *testing.T) {
	st, pdb := private(t, webcamsSeed...)
	r, err := st.MotorwayWebcams(bounded(t), "A101", cams)
	if err != nil || len(r.Rows) != 2 || r.Rows[0].ID != "at" || r.Rows[1].ID != "off" || r.Rows[0].DistanceM > r.Rows[1].DistanceM || r.Rows[1].DistanceM > roads.WebcamsCorridorM {
		t.Fatalf("read %+v %v", r, err)
	}
	if r.Rows[0].Label != "A101 Sausneskamp" || r.Rows[0].Location.Lon != 12.273215 || r.Checks[cams[0]] == nil || r.Checks[cams[0]].At == nil || r.Checks[cams[0]].IntervalS == nil || *r.Checks[cams[0]].IntervalS != 3600 || len(r.Exits) == 0 {
		t.Errorf("read %+v check %+v", r.Rows[0], r.Checks)
	}
	if w := roads.WebcamsOf(r, *r.Checks[cams[0]].At); w.Outcome != roads.OutcomeOK || w.Items[0].Junction == nil {
		t.Errorf("judged %+v", w)
	}
	if r, err = st.MotorwayWebcams(bounded(t), "A99", cams); err != nil || len(r.Rows) != 0 || r.Exits != nil || r.Checks[cams[0]] == nil {
		t.Errorf("no line: %+v %v", r, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayWebcams", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayWebcams(ctx, "A101", cams)
		return err
	})
}

// A camera list never checked reads no check, and no camera beyond the
// corridor reads no junction.
func TestMotorwayWebcamsWithoutACheck(t *testing.T) {
	st, _ := private(t)
	r, err := st.MotorwayWebcams(bounded(t), "A101", cams)
	if err != nil || r.Checks[cams[0]] != nil || len(r.Rows) != 0 || r.Exits != nil {
		t.Errorf("read %+v %v", r, err)
	}
}
