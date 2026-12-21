//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// afirUnregistered is a site family in the charging register and the
// catalogue (as the ingestor registers it) with no source register row: its
// use classes unreviewed, so no answer may carry its sites. On prod
// (2026-12-21) the 52 families of the AFIR operator issues stand so.
const afirUnregistered = "afir_zz_unregistered_stat"

// afirSites is the charging register's AFIR site families, the
// unregistered one included: the table is the register's rows, never a hand
// list.
const afirSites = `select r.feed_key from public.charging_feed_register r where r.feed_key ~ '^afir_' and r.role = 'site'`

// afirFamiliesSeed registers every AFIR site family of the pinned image's
// charging register as the ingestor registers it (ingestor.register_feed's
// catalogue row: its own attribution and licence label), with a source
// register row under its own key (as mobilithek_afir_pump_stat has), one
// site and point each, 150 m apart, and a feed check; and one family with
// the catalogue row and no register row.
var afirFamiliesSeed = []string{
	`insert into public.charging_feed_register (feed_key, source_id, role, site_rank) values ('` + afirUnregistered + `', 'zz', 'site', 99)`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, licence_label, attribution, cadence_s, enabled)
	 select k.feed_key, 'mobilithek', 'Betreiber ' || k.feed_key, case when k.feed_key = '` + afirUnregistered + `' then 'afir-art-20-no-licence' else k.feed_key end,
	        'Lizenz von ' || k.feed_key, 'Quelle: ' || k.feed_key || ' über Mobilithek', 86400, true
	   from (` + afirSites + `) k(feed_key)
	 on conflict (feed_key) do update set licence_id = excluded.licence_id, licence_label = excluded.licence_label,
	        attribution = excluded.attribution, display_name = excluded.display_name, cadence_s = excluded.cadence_s, closed_at = null`,
	`insert into public.source_register (source_id, attribution_text, source_url, licence_label, share_alike, share_alike_database, use_classes,
	        consumer_answers_only, no_redistribution, register_version)
	 select k.feed_key, 'Quelle: ' || k.feed_key || ' über Mobilithek', 'https://example.test/' || k.feed_key, 'Lizenz von ' || k.feed_key,
	        false, false, '{consumer}', true, true, current_date
	   from (` + afirSites + `) k(feed_key) where k.feed_key <> '` + afirUnregistered + `'
	 on conflict (source_id) do update set attribution_text = excluded.attribution_text, licence_label = excluded.licence_label, use_classes = excluded.use_classes`,
	`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at)
	 select 'feed', k.feed_key, now(), now() - interval '1 hour', now() from (` + afirSites + `) k(feed_key)
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at, last_changed_at = excluded.last_changed_at`,
	`insert into public.charging_sites (source_feed, site_id, name, operator, source_version, geom)
	 select k.feed_key, 's1', 'Lader ' || k.feed_key, 'Betreiber ' || k.feed_key, '2026-12-21T00:00:00Z',
	        st_setsrid(st_makepoint(-30, 70 + 0.00135 * row_number() over (order by k.feed_key)), 4326)::geography
	   from (` + afirSites + `) k(feed_key)`,
	`insert into public.charging_points (source_feed, site_id, point_key, connector_types, max_power_kw, geom)
	 select s.source_feed, s.site_id, 'p1', array['iec62196T2'], 22, s.geom from public.charging_sites s where s.source_feed ~ '^afir_'`,
}

// Every AFIR site family's site is answered with that family's own
// attribution and licence, word for word, and its freshness; a family its
// source rule holds is answered by none of it; a register row with no
// register row is never answered (the AFIR operator issues' API AC).
func TestEveryAfirFamilyIsAnsweredWithItsOwnAttributionAndFreshness(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "ENV-003")
	st, cp := private(t, afirFamiliesSeed...)
	// Shown by its source rule (ahead of the catch-all ^afir_ withhold), so
	// only the missing register row can keep it out of an answer.
	plantRule(t, cp, 0, "^"+afirUnregistered+"$", "public", "open")
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	type family struct {
		key  string
		held bool
	}
	rows, err := conn.Query(ctx, `select r.feed_key,
	        coalesce((select k.excluded or k.display_class = 'withhold' from public.contract_source_rules k
	                   where r.feed_key ~ k.pattern order by k.priority limit 1), false)
	   from (`+afirSites+`) r(feed_key) where r.feed_key <> '`+afirUnregistered+`' order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	var table []family
	var keys []string
	for rows.Next() {
		var f family
		if err := rows.Scan(&f.key, &f.held); err != nil {
			t.Fatal(err)
		}
		table = append(table, f)
		keys = append(keys, f.key)
	}
	rows.Close()
	if len(table) < 52 {
		t.Fatalf("the register holds %d AFIR site families", len(table))
	}

	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: append(slices.Clone(keys), afirUnregistered)}}
	a, err := placesService(st).Charging(ctx, k, energy.Query{At: placesAt, RadiusM: 20000, Access: energy.FilterAll, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	answered := map[string]bool{}
	for _, s := range a.Items {
		answered[strings.SplitN(s.ID, ":", 2)[0]] = true
	}
	credited := map[string]int{}
	for i, f := range a.Families {
		credited[f.Source.Family] = i
	}
	for _, f := range table {
		t.Run(f.key, func(t *testing.T) {
			i, ok := credited[f.key]
			if f.held {
				if answered[f.key] || ok {
					t.Errorf("a held family answered (site %v, credited %v)", answered[f.key], ok)
				}
				return
			}
			if !answered[f.key] || !ok {
				t.Fatalf("site answered %v, credited %v", answered[f.key], ok)
			}
			src := a.Families[i]
			if want := "Quelle: " + f.key + " über Mobilithek"; src.Source.AttributionText != want {
				t.Errorf("attribution %q, want %q", src.Source.AttributionText, want)
			}
			if want := "Lizenz von " + f.key; src.Source.Licence != want {
				t.Errorf("licence %q, want %q", src.Source.Licence, want)
			}
			if src.DataAsOf == nil {
				t.Error("no freshness stamp")
			}
		})
	}
	if answered[afirUnregistered] || strings.Contains(fmt.Sprint(a.Families), afirUnregistered) {
		t.Errorf("a family with no register row answered")
	}
}
