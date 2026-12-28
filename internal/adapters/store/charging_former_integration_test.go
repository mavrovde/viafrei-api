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
		v, err := st.FormerChargingSite(bounded(t), slug, fams, time.Now())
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
	if v, err := st.FormerChargingSite(bounded(t), "vf-old-deleted", both, time.Now()); err != nil || v.ID != "" || v.Family != fam || v.ClosedAt == nil || v.LastSlug != nil {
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
		if v, err := st.FormerChargingSite(bounded(t), slug, both, time.Now()); err != nil || v.LastSlug == nil || *v.LastSlug != "vf-old-closed" {
			t.Errorf("the last address of %s: %+v %v", slug, v, err)
		}
	}
	ownerExec(t, pdb, `update public.charging_sites set closed_at = null where source_feed = 'vf_retired' and site_id = 'closed'`)
	ask("vf-old-closed", both, fam+":closed", false)
}

// TestAMissingSiteIsNotClosedByTheDayOfItsAddress: behind a present address a
// site with no row was closed at no known time, however old the address, and so
// behind an earlier one while it has a present one; else it was closed when it
// lost its last address.
func TestAMissingSiteIsNotClosedByTheDayOfItsAddress(t *testing.T) {
	st, _ := private(t,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values
  ('charging', 'vf_gone', 'orphan', 'vfm-present', now() - interval '99 days')`,
		`insert into public.energy_page_slug_history (kind, source_feed, item_id, slug, retired_at) values
  ('charging', 'vf_gone', 'orphan', 'vfm-renamed', now() - interval '99 days'),
  ('charging', 'vf_gone', 'lost', 'vfm-first', '2025-01-02T03:04:05Z'),
  ('charging', 'vf_gone', 'lost', 'vfm-last', '2026-01-02T03:04:05Z'),
  ('charging', 'vf_else', 'lost', 'vfm-other-source', now())`)
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for slug, closed := range map[string]*time.Time{"vfm-present": nil, "vfm-renamed": nil, "vfm-first": &when, "vfm-last": &when} {
		v, err := st.FormerChargingSite(bounded(t), slug, []string{"vf_gone"}, time.Now())
		if err != nil || v.ID != "" || v.Family != "vf_gone" || v.LastSlug != nil || (closed == nil) != (v.ClosedAt == nil) || (closed != nil && !v.ClosedAt.Equal(*closed)) {
			t.Errorf("%s: %+v %v, want closed at %v", slug, v, err, closed)
		}
	}
}

// TestTheLastAddressOfAClosedSiteIsNotAnothersPage: an address that names
// another page now is not where a closed site's earlier address leads.
func TestTheLastAddressOfAClosedSiteIsNotAnothersPage(t *testing.T) {
	st, pdb := private(t,
		`insert into public.charging_sites (source_feed, site_id, name, geom, closed_at) values
  ('vf_retired', 'gone', 'x', 'SRID=4326;POINT(10.02 53.5)', now()), ('vf_retired', 'new', 'x', 'SRID=4326;POINT(10.03 53.5)', null)`,
		`insert into public.energy_page_slug_history (kind, source_feed, item_id, slug, retired_at) values
  ('charging', 'vf_retired', 'gone', 'vfl-first', now() - interval '3 days'), ('charging', 'vf_retired', 'gone', 'vfl-second', now() - interval '2 days'),
  ('charging', 'vf_retired', 'gone', 'vfl-last', now() - interval '1 day')`)
	last := func(want string) {
		t.Helper()
		if v, err := st.FormerChargingSite(bounded(t), "vfl-first", []string{"vf_retired"}, time.Now()); err != nil || v.LastSlug == nil || *v.LastSlug != want {
			t.Errorf("%+v %v, want %s", v, err, want)
		}
	}
	last("vfl-last")
	ownerExec(t, pdb, `insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values ('fuel', '', 'station', 'vfl-last', now())`)
	last("vfl-last") // a fuel page is another address
	ownerExec(t, pdb, `insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values ('charging', 'vf_retired', 'new', 'vfl-last', now())`)
	last("vfl-second")
}

// TestASiteOfASourceThatAnswersNoMoreIsToldToEveryKey: from the day the
// register says, also when the key may not read the source or its rule
// withholds it; a source that is only withheld is not told, nor is a site
// withheld by its own terms.
func TestASiteOfASourceThatAnswersNoMoreIsToldToEveryKey(t *testing.T) {
	st, _ := private(t,
		`insert into public.charging_sites (source_feed, site_id, name, geom, confidentiality) values
  ('vf_dropped', 'open', 'x', 'SRID=4326;POINT(10.01 53.5)', null), ('vf_dropped', 'secret', 'x', 'SRID=4326;POINT(10.02 53.5)', 'restrictedToAuthorities'),
  ('vf_held', 'open', 'x', 'SRID=4326;POINT(10.03 53.5)', null)`,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values
  ('charging', 'vf_dropped', 'open', 'vfd-open', now()), ('charging', 'vf_dropped', 'secret', 'vfd-secret', now()), ('charging', 'vf_held', 'open', 'vfd-held', now())`,
		`insert into public.contract_source_rules (priority, pattern, excluded, audience, display_class) values (0, '^vf_(dropped|held)$', false, 'public', 'withhold')`,
		`insert into public.charging_feed_register (feed_key, source_id, role, site_rank, answers_until, writer) values
  ('vf_dropped', 'vf_dropped', 'site', 9, '2026-01-02T03:04:05Z', 'app'), ('vf_held', 'vf_held', 'site', 9, null, 'app')`)
	until := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct {
		slug string
		at   time.Time
		told bool
	}{{"vfd-open", until, true}, {"vfd-open", until.Add(-time.Second), false}, {"vfd-secret", until, false}, {"vfd-held", until, false}} {
		for _, fams := range [][]string{nil, {"vf_dropped", "vf_held"}} {
			v, err := st.FormerChargingSite(bounded(t), c.slug, fams, c.at)
			if err != nil || (v.Family == "vf_dropped") != c.told || (c.told && (v.ClosedAt != nil || v.AnswersUntil == nil || !v.AnswersUntil.Equal(until))) || (!c.told && v != (energy.Former{})) {
				t.Errorf("%s of %v at %v: %+v %v, told %v", c.slug, fams, c.at, v, err, c.told)
			}
		}
	}
}
