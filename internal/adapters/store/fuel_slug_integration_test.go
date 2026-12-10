//go:build integration

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The platform's read of the station a fuel page slug names, frozen: the
// slug's owner (ENERGY_PAGE_SLUG_OWNER_SQL, kind fuel), else the station
// behind the key the slug ends with (FUEL_PAGE_SQL over the open stations,
// two rows a collision); the view inlined as the database defines it.
const (
	tileFuelSlugOwner = `
  select c.source_feed, c.item_id, 'current' as via from public.energy_page_slugs c where c.kind = 'fuel' and c.slug = $1::text
  union all
  select h.source_feed, h.item_id, 'history' as via from public.energy_page_slug_history h
   where h.kind = 'fuel' and h.slug = $1::text
     and not exists (select 1 from public.energy_page_slugs c where c.kind = 'fuel' and c.slug = $1::text)
  limit 1`
	tileFuelPageByKey = `
  select s.id from (select * from public.fuel_stations where deleted_at is null) s
   where vf_page_key('fuel:' || s.id) = $1::text order by s.id limit 2`
)

// A fuel page slug names the station the platform's page names: the slug
// table's owner first, else the open station behind the key it ends with;
// a charging page's slug, an unknown slug, a key of a withdrawn station and
// an id that is no slug name none.
func TestAFuelPageSlugNamesThePlatformsStation(t *testing.T) {
	req.Covers(t, "FR-ENERGY-003")
	var a, b, c, d string
	owner(t, `select (array_agg(id order by id))[1], (array_agg(id order by id))[2], (array_agg(id order by id))[3], (array_agg(id order by id))[4]
from fuel_stations where deleted_at is null and geom is not null`, &a, &b, &c, &d)
	var keyB, keyC string
	owner(t, `select vf_page_key('fuel:' || '`+b+`'), vf_page_key('fuel:' || '`+c+`')`, &keyB, &keyC)
	st, cp := private(t,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values
		   ('fuel', '', '`+a+`', 'tanke-nordring', now()), ('fuel', '', '`+d+`', 'tanke-alt-`+keyB+`', now()),
		   ('charging', 'ein_feed', '`+b+`', 'nur-laden', now())
		 on conflict do nothing`,
		`update public.fuel_stations set deleted_at = now() where id = '`+c+`'`)
	ctx := bounded(t)
	o, err := pgx.Connect(ctx, cp.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	for slug, want := range map[string]string{
		"tanke-nordring":           a,
		"tanke-alt-" + keyB:        d, // the owner wins over the key it ends with
		"aral-musterweg-" + keyB:   b, // published before slugs were stored
		"nur-laden":                "",
		"no-such-page":             "",
		"aral-geschlossen-" + keyC: "", // the station is withdrawn
		"tk:1":                     "",
	} {
		got, err := st.FuelStationOfSlug(ctx, slug)
		if err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", slug, got, err, want)
		}
		// The platform's read names the same station.
		var origin, item, via string
		platform := ""
		switch err := o.QueryRow(ctx, tileFuelSlugOwner, slug).Scan(&origin, &item, &via); {
		case err == nil:
			platform = item
		case errors.Is(err, pgx.ErrNoRows):
			if m := pageKeyOf(slug); m != "" {
				rows, _ := o.Query(ctx, tileFuelPageByKey, m)
				ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
				if err != nil {
					t.Fatal(err)
				}
				if len(ids) == 1 {
					platform = ids[0]
				}
			}
		default:
			t.Fatal(err)
		}
		if slug != "tk:1" && got != platform {
			t.Errorf("%s: the API %q, the platform %q", slug, got, platform)
		}
	}
}

// pageKeyOf is the ten lower-case letters a slug ends with after a hyphen,
// the platform's pageKeyOfSlug; "" when it ends with none.
func pageKeyOf(slug string) string {
	n := len(slug)
	if n < 11 || slug[n-11] != '-' {
		return ""
	}
	for _, r := range slug[n-10:] {
		if r < 'a' || r > 'z' {
			return ""
		}
	}
	return slug[n-10:]
}
