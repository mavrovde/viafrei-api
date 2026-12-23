//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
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

// afirShared is the licence_id the catalogue rows of 15 AFIR families share
// on prod (2026-12-21): without a link, all 15 would resolve to its one
// register row and answer with its text.
const afirShared = "mobilithek_afir_shared"

// afirSharedCount is how many families share it, as on prod.
const afirSharedCount = 15

// afirShown and afirHeld are the AFIR site families of the pinned image's
// own seed (viafrei-database 0.30.0, head 417) by the store's predicate
// (store.ShownFamilies: not excluded, not withheld, a public audience, no
// hold reason): the families a public key is answered with, and those it is
// answered with none of. Both branches of the test below are run, each by
// its number; a new pin that moves a family fails here and is restated.
const (
	afirShown = 52
	afirHeld  = 9
)

// afirFamiliesSeed gives the pinned image's AFIR site families prod's shape:
// a catalogue row as ingestor.register_feed writes it, with its own texts
// (never the register's, so an answer shows which one it read), the first 15
// under one shared licence_id whose register row has a third text; a source
// register row and a feed_source_links row under the family's own key (as
// viafrei-database 0404 adds them); one site and point each, 150 m apart; a
// feed check whose two instants differ. And one family with a catalogue row
// and no register row or link.
var afirFamiliesSeed = []string{
	`insert into public.charging_feed_register (feed_key, source_id, role, site_rank) values ('` + afirUnregistered + `', 'zz', 'site', 99)`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, licence_label, attribution, cadence_s, enabled)
	 select k.feed_key, 'mobilithek', 'Betreiber ' || k.feed_key,
	        case when k.feed_key = '` + afirUnregistered + `' then 'afir-art-20-no-licence'
	             when row_number() over (order by k.feed_key) <= ` + fmt.Sprint(afirSharedCount) + ` then '` + afirShared + `' else k.feed_key end,
	        'Katalog-Lizenz ' || k.feed_key, 'Katalog: ' || k.feed_key, 86400, true
	   from (` + afirSites + `) k(feed_key)
	 on conflict (feed_key) do update set licence_id = excluded.licence_id, licence_label = excluded.licence_label,
	        attribution = excluded.attribution, display_name = excluded.display_name, cadence_s = excluded.cadence_s, closed_at = null`,
	`insert into public.source_register (source_id, attribution_text, source_url, licence_label, share_alike, share_alike_database, use_classes,
	        consumer_answers_only, no_redistribution, register_version)
	 values ('` + afirShared + `', 'Quelle: geteilte Lizenzzeile', 'https://example.test/shared', 'Geteilte Lizenz', false, false, '{consumer}', true, true, current_date)
	 on conflict (source_id) do update set attribution_text = excluded.attribution_text, licence_label = excluded.licence_label, use_classes = excluded.use_classes`,
	`insert into public.source_register (source_id, attribution_text, source_url, licence_label, share_alike, share_alike_database, use_classes,
	        consumer_answers_only, no_redistribution, register_version)
	 select k.feed_key, 'Register: ' || k.feed_key || ' über Mobilithek', 'https://example.test/' || k.feed_key, 'Register-Lizenz ' || k.feed_key,
	        false, false, '{consumer}', true, true, current_date
	   from (` + afirSites + `) k(feed_key) where k.feed_key <> '` + afirUnregistered + `'
	 on conflict (source_id) do update set attribution_text = excluded.attribution_text, licence_label = excluded.licence_label, use_classes = excluded.use_classes`,
	`insert into public.feed_source_links (feed_key, source_id)
	 select k.feed_key, k.feed_key from (` + afirSites + `) k(feed_key) where k.feed_key <> '` + afirUnregistered + `'
	 on conflict (feed_key) do update set source_id = excluded.source_id`,
	`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at)
	 select 'feed', k.feed_key, date_trunc('second', now()) - interval '10 minutes', date_trunc('second', now()) - interval '1 hour', now()
	   from (` + afirSites + `) k(feed_key)
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at, last_changed_at = excluded.last_changed_at`,
	`insert into public.charging_sites (source_feed, site_id, name, operator, source_version, geom)
	 select k.feed_key, 's1', 'Lader ' || row_number() over (order by k.feed_key), 'Betreiber ' || k.feed_key, '2026-12-21T00:00:00Z',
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
		key, attribution, licence string
		held                      bool
		asOf                      time.Time
	}
	// what each family must answer with, read from the rows, never rebuilt here:
	// the attribution of its OWN register row (0404's link), the licence label
	// contract_sources names (the catalogue's first), and the feed check's
	// last_changed_at (control.data_status carries it; the seed sets the
	// check's last success 50 minutes later, so the two cannot be mistaken)
	rows, err := conn.Query(ctx, `select r.feed_key, g.attribution_text, c.licence_label,
	        r.feed_key <> all((`+store.ShownFamilies(`(select array_agg(x.feed_key) from (`+afirSites+`) x)`)+`)::text[]),
	        f.last_changed_at
	   from (`+afirSites+`) r(feed_key)
	   join public.feed_source_links l on l.feed_key = r.feed_key
	   join public.source_register g on g.source_id = l.source_id
	   join public.feed_catalog c on c.feed_key = r.feed_key
	   join control.feed_state f on f.ledger = 'feed' and f.key = r.feed_key
	  where r.feed_key <> '`+afirUnregistered+`' order by 1`)
	if err != nil {
		t.Fatal(err)
	}
	var table []family
	var keys []string
	for rows.Next() {
		var f family
		if err := rows.Scan(&f.key, &f.attribution, &f.licence, &f.held, &f.asOf); err != nil {
			t.Fatal(err)
		}
		table = append(table, f)
		keys = append(keys, f.key)
	}
	rows.Close()
	// prod's shape: 15 catalogue rows share one licence_id, so only the link
	// keeps their answers off the shared register row's text
	var shared int
	if err := conn.QueryRow(ctx, `select count(*) from public.feed_catalog where licence_id = $1`, afirShared).Scan(&shared); err != nil || shared != afirSharedCount {
		t.Fatalf("%d catalogue rows share %s (%v)", shared, afirShared, err)
	}
	var shown, held int
	for _, f := range table {
		if f.held {
			held++
		} else {
			shown++
		}
	}
	if shown != afirShown || held != afirHeld {
		t.Fatalf("the register holds %d shown and %d held AFIR site families, want %d and %d", shown, held, afirShown, afirHeld)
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
			// the register's text, never the catalogue's nor the shared licence row's
			if want := "Register: " + f.key + " über Mobilithek"; src.Source.AttributionText != want || f.attribution != want {
				t.Errorf("attribution %q, want the register row's %q (read %q)", src.Source.AttributionText, want, f.attribution)
			}
			if src.Source.Licence != f.licence {
				t.Errorf("licence %q, want %q", src.Source.Licence, f.licence)
			}
			if src.DataAsOf == nil || !src.DataAsOf.Equal(f.asOf) {
				t.Errorf("freshness stamp %v, want the feed check's last change %v", src.DataAsOf, f.asOf)
			}
		})
	}
	if answered[afirUnregistered] || strings.Contains(fmt.Sprint(a.Families), afirUnregistered) {
		t.Errorf("a family with no register row answered")
	}
}
