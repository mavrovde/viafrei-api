//go:build integration

package store_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// formerFuel are an open filling station with a present and an earlier page
// address, one its source lists no more, one without a page, an earlier address
// of a station that has no row, and two the platform took back itself.
var formerFuel = []string{
	`insert into public.fuel_stations (id, name, source, source_feed, geom, deleted_at, deleted_reason) values
  ('vff-1', 'Offen', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.1 53.1)', null, null),
  ('vff-2', 'Zu', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.2 53.1)', '2026-01-02T03:04:05Z', 'not_listed_by_source'),
  ('vff-3', 'Ohne Seite', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.3 53.1)', null, null),
  ('vff-5', 'Doppelt', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.4 53.1)', '2026-01-02T03:04:05Z', 'duplicate'),
  ('vff-6', 'Ohne Grund', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.5 53.1)', '2026-01-02T03:04:05Z', null)`,
	`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values
  ('fuel', '', 'vff-1', 'vff-now', now()), ('fuel', '', 'vff-2', 'vff-closed-now', now()),
  ('fuel', '', 'vff-5', 'vff-double-now', now())`,
	`insert into public.energy_page_slug_history (kind, source_feed, item_id, slug, retired_at) values
  ('fuel', '', 'vff-1', 'vff-old', now()), ('fuel', '', 'vff-2', 'vff-closed', now()),
  ('fuel', '', 'vff-3', 'vff-no-page', now()), ('fuel', '', 'vff-4', 'vff-no-row', now()),
  ('fuel', '', 'vff-5', 'vff-double', now()), ('fuel', '', 'vff-6', 'vff-no-reason', now()),
  ('charging', 'vff_feed', 'vff-1', 'vff-charging', now())`,
}

// TestAFormerFuelSlugNamesThePresentOneOfAnOpenStationWithAnAddressAsThePageListDoes: one address in full, of a family
// the key may read, answers the present one; a prefix, a wildcard, two
// addresses and another kind's address answer nothing (ruling 2026-12-28,
// C1, C4, C5). An open station with a present address is the page list's own
// condition; the list itself is closed to the API's role for fuel.
func TestAFormerFuelSlugNamesThePresentOneOfAnOpenStationWithAnAddressAsThePageListDoes(t *testing.T) {
	st, _ := private(t, formerFuel...)
	fams := []string{"vff_feed"}
	for _, slug := range []string{"vff-old", "vff-now"} {
		v, err := st.FormerFuelStation(bounded(t), slug, fams)
		if err != nil || v.ID != "vff-1" || v.Family != "vff_feed" || v.ClosedAt != nil || v.LastSlug == nil || *v.LastSlug != "vff-now" {
			t.Errorf("%s: %+v %v", slug, v, err)
		}
	}
	for _, slug := range []string{"vff-closed", "vff-closed-now"} {
		if v, err := st.FormerFuelStation(bounded(t), slug, fams); err != nil || v.ID != "vff-2" || v.ClosedAt == nil || v.LastSlug == nil || *v.LastSlug != "vff-closed-now" {
			t.Errorf("%s: %+v %v", slug, v, err)
		}
	}
	if v, err := st.FormerFuelStation(bounded(t), "vff-no-page", fams); err != nil || v.ID != "vff-3" || v.LastSlug != nil || v.ClosedAt != nil {
		t.Errorf("no page: %+v %v", v, err)
	}
	if v, err := st.FormerFuelStation(bounded(t), "vff-no-row", fams); err != nil || v.ID != "vff-4" || v.Family != "" {
		t.Errorf("no row: %+v %v", v, err)
	}
	for _, slug := range []string{"vff-ol", "vff-ol_", "vff-ol%", "vff-*", "vff-old,vff-closed", "vff-old vff-closed", "vff-charging", "vff-nobody", "",
		// taken back by the platform itself, not ended by its source
		"vff-double-now", "vff-double", "vff-no-reason"} {
		if v, err := st.FormerFuelStation(bounded(t), slug, fams); err != nil || v != (energy.Former{}) {
			t.Errorf("%q: %+v %v", slug, v, err)
		}
	}
	for _, other := range [][]string{nil, {}, {"another_feed"}} {
		if v, err := st.FormerFuelStation(bounded(t), "vff-old", other); err != nil || v != (energy.Former{}) {
			t.Errorf("families %v: %+v %v", other, v, err)
		}
	}
	if v, err := st.FormerFuelStation(bounded(t), "vff-no-row", nil); err != nil || v != (energy.Former{}) {
		t.Errorf("no row, no family: %+v %v", v, err)
	}
}

// withdrawnFuel gives the withdrawn station of formerFuel its facts, a listing,
// a later price answer, one another source gave later and one taken back.
var withdrawnFuel = append(append([]string{}, formerFuel...),
	`update public.fuel_stations set brand = 'Marke', street = 'Ring', house_no = '1a', postcode = '20095', city = 'Hamburg',
  whole_day = true, detail_refreshed_at = now(), last_seen_at = '2026-01-01T01:00:00Z' where id in ('vff-1', 'vff-2')`,
	`insert into public.fuel_price_latest (station_id, product, price, is_open, observed_at, source_feed, deleted_at) values
  ('vff-2', 'e5', 1.799, true, '2026-01-01T02:00:00Z', 'vff_feed', null),
  ('vff-2', 'e10', null, false, '2026-01-01T03:00:00Z', 'vff_feed', null),
  ('vff-2', 'diesel', 1.6, true, '2026-01-01T05:00:00Z', 'vff_other', null)`)

// TestAWithdrawnFuelStationGivesItsLastFactsAlone: the last facts without a
// price, an opening state or hours, reported last by its newest price answer
// or listing (ruling 2026-12-28, F3, F4, F6), to a family that may read it; an
// open station gives none, and no other read has the withdrawn one (F8).
func TestAWithdrawnFuelStationGivesItsLastFactsAlone(t *testing.T) {
	st, cp := private(t, withdrawnFuel...)
	fams := []string{"vff_feed"}
	at := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	v, err := st.WithdrawnFuelStation(bounded(t), "vff-2", fams)
	if err != nil || v.LastReported == nil || !v.LastReported.Equal(at) {
		t.Fatalf("%+v %v", v, err)
	}
	v.LastReported = nil
	text := func(s string) *string { return &s }
	want := energy.FuelStationPage{Address: energy.Address{Street: text("Ring"), HouseNumber: text("1a"), Postcode: text("20095"), City: text("Hamburg")}}
	want.ID, want.Name, want.Brand, want.Family, want.Location.Lat, want.Location.Lon = "vff-2", text("Zu"), text("Marke"), "vff_feed", 53.1, 10.2
	if !reflect.DeepEqual(v, want) {
		t.Errorf("%+v, want %+v", v, want)
	}
	for id, fams := range map[string][]string{"vff-1": fams, "vff-4": fams, "vff-5": fams, "vff-6": fams, "vff-2": {"vff_other"}} {
		if v, err := st.WithdrawnFuelStation(bounded(t), id, fams); !errors.Is(err, energy.ErrNotFound) || v.ID != "" {
			t.Errorf("%s of %v: %+v %v", id, fams, v, err)
		}
	}
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(bounded(t)) }()
	if _, err := conn.Exec(bounded(t), `update public.fuel_stations set last_seen_at = '2026-01-01T04:00:00Z' where id = 'vff-2'`); err != nil {
		t.Fatal(err)
	}
	if v, err := st.WithdrawnFuelStation(bounded(t), "vff-2", fams); err != nil || !v.LastReported.Equal(at.Add(time.Hour)) {
		t.Errorf("listed later: %+v %v", v, err)
	}

	near, err := st.FuelNear(bounded(t), energy.FuelQuery{At: want.Location, RadiusM: 20000}, fams)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, n := range near {
		got[n.ID] = true
	}
	if !got["vff-1"] || !got["vff-3"] || got["vff-2"] {
		t.Errorf("near: %v", got)
	}
}
