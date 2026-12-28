//go:build integration

package store_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// formerFuel are an open filling station with a present and an earlier page
// address, a withdrawn one, one without a page, and an earlier address of a
// station that has no row.
var formerFuel = []string{
	`insert into public.fuel_stations (id, name, source, source_feed, geom, deleted_at) values
  ('vff-1', 'Offen', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.1 53.1)', null),
  ('vff-2', 'Zu', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.2 53.1)', '2026-01-02T03:04:05Z'),
  ('vff-3', 'Ohne Seite', 'vff_feed', 'vff_feed', 'SRID=4326;POINT(10.3 53.1)', null)`,
	`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values
  ('fuel', '', 'vff-1', 'vff-now', now()), ('fuel', '', 'vff-2', 'vff-closed-now', now())`,
	`insert into public.energy_page_slug_history (kind, source_feed, item_id, slug, retired_at) values
  ('fuel', '', 'vff-1', 'vff-old', now()), ('fuel', '', 'vff-2', 'vff-closed', now()),
  ('fuel', '', 'vff-3', 'vff-no-page', now()), ('fuel', '', 'vff-4', 'vff-no-row', now()),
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
		if v, err := st.FormerFuelStation(bounded(t), slug, fams); err != nil || v.ID != "vff-2" || v.ClosedAt == nil || v.LastSlug != nil {
			t.Errorf("%s: %+v %v", slug, v, err)
		}
	}
	if v, err := st.FormerFuelStation(bounded(t), "vff-no-page", fams); err != nil || v.ID != "vff-3" || v.LastSlug != nil || v.ClosedAt != nil {
		t.Errorf("no page: %+v %v", v, err)
	}
	if v, err := st.FormerFuelStation(bounded(t), "vff-no-row", fams); err != nil || v.ID != "vff-4" || v.Family != "" {
		t.Errorf("no row: %+v %v", v, err)
	}
	for _, slug := range []string{"vff-ol", "vff-ol_", "vff-ol%", "vff-*", "vff-old,vff-closed", "vff-old vff-closed", "vff-charging", "vff-nobody", ""} {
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
