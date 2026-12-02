//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// TestAChargingPageSlugNamesItsPlacesRecord: a charging page slug names the
// record its place's page stands for, the least id of one source's open
// records with an open point at one coordinate, and the site read carries
// that page's slug, its published address and its points' plugs. A slug
// assigned to another record of the place names the same record; a keyed
// address without a slug row is read by its key; a slug no record carries,
// or one that cannot be a slug, names none.
func TestAChargingPageSlugNamesItsPlacesRecord(t *testing.T) {
	st, pdb := private(t)
	var fam, raw string
	ownerOf(t, pdb, `select s.source_feed, s.site_id from public.charging_sites s
where s.deleted_at is null and s.closed_at is null and s.access_private is not true and s.confidentiality is null
  and exists (select 1 from public.charging_points p where p.source_feed = s.source_feed and p.site_id = s.site_id and p.deleted_at is null and p.closed_at is null)
order by 1, 2 limit 1`, &fam, &raw)
	id := fam + ":" + raw
	same := `public.charging_sites s where s.source_feed = '` + fam + `' and s.site_id = '` + raw + `'`
	ownerExec(t, pdb,
		// Another record of the place, later by id, with a point; one earlier
		// by id without any; one elsewhere, with a point, under no slug.
		`insert into public.charging_sites (source_feed, site_id, name, operator, street, house_number, postcode, city, geom)
select s.source_feed, v.id, s.name, s.operator, 'Ludwigstr.', '6', null, 'Köln', case when v.m = 0 then s.geom else st_project(s.geom, v.m, 0) end
from (values ('~later', 0), ('!earlier', 0), ('~elsewhere', 500)) v(id, m), `+same,
		`insert into public.charging_points (source_feed, site_id, point_key, connector_types, max_power_kw, geom)
select s.source_feed, s.site_id, s.site_id || '-1', array['iec62196T2COMBO', 'iec62196T2'], 150, s.geom
from public.charging_sites s where s.source_feed = '`+fam+`' and s.site_id in ('~later', '~elsewhere')`,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values
  ('charging', '`+fam+`', '`+raw+`', 'test-place-page', now()), ('charging', '`+fam+`', '~later', 'test-place-later', now())`)
	var key string
	ownerOf(t, pdb, `select vf_page_key('charging:`+fam+`:~elsewhere')`, &key)
	if raw >= "~later" {
		t.Fatalf("the fixture's record %q must come before the planted ones", raw)
	}
	for slug, want := range map[string]string{
		"test-place-page": id, "test-place-later": id,
		"renamed-street-" + key: fam + ":~elsewhere",
		"no-such-page":          "", "renamed-street-" + strings.ToUpper(key): "", "street-12345": "", "a:b": "",
	} {
		got, err := st.ChargingSiteOfSlug(bounded(t), slug)
		if err != nil || got != want {
			t.Errorf("%q names %q, %v; want %q", slug, got, err, want)
		}
	}
	readAs := func(id string, slugs bool) energy.Site {
		sites, _, _, _, err := st.ChargingNear(bounded(t), energy.Query{SiteID: id, Access: energy.FilterAll, Limit: 1, PageSlugs: slugs}, []string{fam}, time.Now())
		if err != nil || len(sites) != 1 {
			t.Fatalf("%s: %+v %v", id, sites, err)
		}
		return sites[0]
	}
	read := func(id string) energy.Site { return readAs(id, true) }
	// A read without slugs (every key's but the site's) reads no page.
	if s := readAs(fam+":~later", false); s.Slug != nil || s.Address.Street == nil {
		t.Errorf("without slugs: %+v", s)
	}
	if s := read(fam + ":~later"); s.Slug == nil || *s.Slug != "test-place-page" || s.Address.Street == nil || *s.Address.Street != "Ludwigstr." ||
		*s.Address.HouseNumber != "6" || s.Address.Postcode != nil || *s.Address.City != "Köln" ||
		len(s.Points) != 1 || !slices.Equal(s.Points[0].ConnectorTypes, []string{"iec62196T2COMBO", "iec62196T2"}) {
		t.Errorf("the later record: %+v", s)
	}
	if s := read(fam + ":~elsewhere"); s.Slug != nil {
		t.Errorf("a record under no slug: %q", *s.Slug)
	}
}
