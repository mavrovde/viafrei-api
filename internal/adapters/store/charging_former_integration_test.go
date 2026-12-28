//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// TestARetiredChargingSlugNamesItsSiteOnlyWhereItMayBeRead: a slug of the
// history names its place's record, with when its site was closed. A site
// withheld by its own terms, by its source's rule or of another family, and one
// no longer held answer as a slug nobody had, open or closed.
func TestARetiredChargingSlugNamesItsSiteOnlyWhereItMayBeRead(t *testing.T) {
	const (
		fam, ruled = "vf_retired", "vf_ruled"
		closed     = "'2026-01-02T03:04:05Z'"
	)
	st, pdb := private(t,
		`insert into public.charging_sites (source_feed, site_id, name, geom, closed_at, confidentiality) values
  ('vf_retired', 'open', 'x', 'SRID=4326;POINT(10.01 53.5)', null, null),
  ('vf_retired', 'closed', 'x', 'SRID=4326;POINT(10.02 53.5)', `+closed+`, null),
  ('vf_retired', 'withdrawn', 'x', 'SRID=4326;POINT(10.08 53.5)', null, null),
  ('vf_retired', 'moved', 'x', 'SRID=4326;POINT(10.03 53.5)', `+closed+`, null),
  ('vf_retired', 'moved-new', 'x', 'SRID=4326;POINT(10.03 53.5)', null, null),
  ('vf_retired', 'private', 'Privat', 'SRID=4326;POINT(10.04 53.5)', `+closed+`, null),
  ('vf_retired', 'private-open', 'Privat', 'SRID=4326;POINT(10.05 53.5)', null, null),
  ('vf_retired', 'secret', 'x', 'SRID=4326;POINT(10.06 53.5)', `+closed+`, 'restrictedToAuthorities'),
  ('vf_ruled', 'held', 'x', 'SRID=4326;POINT(10.07 53.5)', `+closed+`, null)`,
		`update public.charging_sites set deleted_at = `+closed+` where source_feed = 'vf_retired' and site_id = 'withdrawn'`,
		`insert into public.charging_points (source_feed, site_id, point_key, geom) values ('vf_retired', 'moved-new', 'p1', 'SRID=4326;POINT(10.03 53.5)')`,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values ('charging', 'vf_retired', 'open', 'vf-new', now())`,
		`insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) values (0, '^vf_ruled$', false, 'public', 'withhold')`,
		`insert into public.energy_page_slug_history (kind, slug, source_feed, item_id, retired_at)
select 'charging', 'vf-old-' || v, case v when 'held' then 'vf_ruled' else 'vf_retired' end, v, now()
from unnest(array['open', 'closed', 'withdrawn', 'moved', 'private', 'private-open', 'secret', 'held', 'deleted']) v`)
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	both := []string{fam, ruled}
	ask := func(slug string, fams []string, id string, closed bool) {
		t.Helper()
		v, err := st.FormerChargingSite(bounded(t), slug, fams)
		if err != nil || v.ID != id || (v.Family == "") != (id == "") || (v.ClosedAt != nil) != closed || (closed && !v.ClosedAt.Equal(when)) {
			t.Errorf("%q of %v names %+v, %v; want %q, closed %v", slug, fams, v, err, id, closed)
		}
	}
	ask("vf-old-open", both, fam+":open", false)
	ask("vf-old-closed", both, fam+":closed", true)
	ask("vf-old-withdrawn", both, fam+":withdrawn", true)
	ask("vf-old-moved", both, fam+":moved-new", true)
	for _, slug := range []string{"vf-old-private", "vf-old-private-open", "vf-old-secret", "vf-old-held", "vf-nobody", "a:b"} {
		ask(slug, both, "", false)
	}
	// A present slug names its site too; one whose site is held no more, its
	// source and when the address ended.
	ask("vf-new", both, fam+":open", false)
	if v, err := st.FormerChargingSite(bounded(t), "vf-old-deleted", both); err != nil || v.ID != "" || v.Family != fam || v.ClosedAt == nil || v.LastSlug != nil {
		t.Errorf("a site held no more: %+v %v", v, err)
	}
	ask("vf-old-open", []string{ruled}, "", false)
	ask("vf-old-closed", nil, "", false)
	// The present addresses do not name a retired slug, and the site it
	// names is read under the slug it has now.
	if id, err := st.ChargingSiteOfSlug(bounded(t), "vf-old-open"); err != nil || id != "" {
		t.Errorf("a retired slug is present: %q %v", id, err)
	}
	sites, _, _, _, err := st.ChargingNear(bounded(t), energy.Query{SiteID: fam + ":open", Access: energy.FilterAll, Limit: 1, PageSlugs: true}, both, time.Now())
	if err != nil || len(sites) != 1 || sites[0].Slug == nil || *sites[0].Slug != "vf-new" {
		t.Errorf("the site: %+v %v", sites, err)
	}
	// A closed site is read with its last facts only by who asks for one
	// closed since then; its last address is the newest it had.
	one := energy.Query{SiteID: fam + ":closed", Access: energy.FilterAll, Limit: 1, PageSlugs: true}
	for since, n := range map[time.Time]int{{}: 0, when: 1, when.Add(-time.Hour): 1, when.Add(time.Second): 0} {
		one.ClosedSince = since
		sites, _, _, _, err := st.ChargingNear(bounded(t), one, both, time.Now())
		if err != nil || len(sites) != n || (n == 1 && (sites[0].LastReported == nil || sites[0].Slug != nil)) {
			t.Errorf("closed since %v: %+v %v, want %d", since, sites, err, n)
		}
	}
	ownerExec(t, pdb, `insert into public.energy_page_slug_history (kind, slug, source_feed, item_id, retired_at) values ('charging', 'vf-older-closed', 'vf_retired', 'closed', now() - interval '9 days')`)
	for _, slug := range []string{"vf-old-closed", "vf-older-closed"} {
		if v, err := st.FormerChargingSite(bounded(t), slug, both); err != nil || v.LastSlug == nil || *v.LastSlug != "vf-old-closed" {
			t.Errorf("the last address of %s: %+v %v", slug, v, err)
		}
	}
	ownerExec(t, pdb, `update public.charging_sites set closed_at = null where source_feed = 'vf_retired' and site_id = 'closed'`)
	ask("vf-old-closed", both, fam+":closed", false)
}
