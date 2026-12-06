//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// messagesSeed is a Land police message and a relayed one at A101's
// junction Sausneskamp, a message 5 km off the line, a message of a
// publisher not checked within its cadences; the register's junctions
// seed a municipality at each.
func messagesSeed() []string {
	at := "st_setsrid(st_makepoint(12.273215, 50.840925), 4326)"
	rows := append(publisherFeed("traffic_sh", "1 minute"), publisherFeed("nms_events", "1 minute")...)
	rows = append(rows, publisherFeed("traffic_bw", "2 hours")...)
	return append(rows,
		publisherEvent("traffic_sh", "sh1", "accident", `'{}'::jsonb`, "geom = "+at, "road_number = 'A101'"),
		publisherEvent("nms_events", "nms1", "accident", `'{}'::jsonb`, "geom = "+at, "road_number = null"),
		publisherEvent("traffic_sh", "far", "accident", `'{}'::jsonb`, "geom = st_setsrid(st_makepoint(12.273215, 50.885925), 4326)", "road_number = 'A101'"),
		publisherEvent("traffic_bw", "stale", "accident", `'{}'::jsonb`, "geom = "+at, "road_number = 'A101'"))
}

// The messages along the motorway: the events of the families within the
// corridor of its line, each publisher only while checked; the
// municipalities the relay rule asks for; the police sources' checks; the
// road's Länder and junctions. A road with no line reads no event; every
// statement's fault fails the read.
func TestMotorwayMessagesReadTheCorridor(t *testing.T) {
	st, pdb := private(t, messagesSeed()...)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	fams := []string{"traffic_sh", "nms_events", "traffic_bw"}
	r, err := st.MotorwayMessages(ctx, "A101", fams, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, row := range r.Rows {
		keys = append(keys, row.SourceKey)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"nms1", "sh1"}) {
		t.Fatalf("rows %v", keys)
	}
	if len(r.Munis) == 0 || r.Munis[0].AGS == "" {
		t.Errorf("munis %+v", r.Munis)
	}
	if c, ok := r.Checks["traffic_sh"]; !ok || c.At == nil || c.IntervalS == nil || *c.IntervalS != 300 {
		t.Errorf("checks %+v", r.Checks)
	}
	if len(r.Lands) == 0 || len(r.Exits) == 0 || r.Exits[0].Order == nil {
		t.Errorf("lands %v exits %+v", r.Lands, r.Exits)
	}
	m, _ := roads.MessagesAlong(r, "A101", time.Now())
	if m.Outcome != roads.OutcomeOK || len(m.Items) == 0 || m.Items[0].Junction == nil {
		t.Errorf("judged %+v", m)
	}
	// no line: no event, the checks still
	if r, err = st.MotorwayMessages(ctx, "A99", fams, time.Now()); err != nil || len(r.Rows) != 0 || r.Exits != nil || r.Munis != nil || len(r.Lands) != 0 {
		t.Errorf("no line: %+v %v", r, err)
	}
	// no family: no event
	if r, err = st.MotorwayMessages(ctx, "A101", nil, time.Now()); err != nil || len(r.Rows) != 0 || r.Exits != nil || len(r.Lands) == 0 {
		t.Errorf("no family: %+v %v", r, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayMessages", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayMessages(access.WithAudience(ctx, access.AudienceOwn), "A101", fams, time.Now())
		return err
	})
}
