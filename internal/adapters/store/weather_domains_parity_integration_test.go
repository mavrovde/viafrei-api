//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// weatherPlatformReads are the statements that read the platform's warnings
// (public.weather_warnings, weather_warning_english) as they were
// before they read the domain tables (domains.weather_warnings and
// domains.weather_warnings_en), frozen by name.
func weatherPlatformReads(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile("testdata/weather_platform_reads.json")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	// The English texts' own table, view and function are gone from the
	// platform's schema: the test schema holds them as they stood (base_seed.sql).
	for name, sql := range out {
		out[name] = strings.NewReplacer(" weather_warning_english(", " vf_test.weather_warning_english(", " weather_warnings_en_live ", " vf_test.weather_warnings_en_live ").Replace(sql)
	}
	// Each now says which source an English text comes from, which the
	// platform's had in its text: carried here, as it had one alone.
	for name, c := range map[string][2]string{
		"api_motorway_warnings":     {", w.level_source", englishOf},
		"api_weather_cell_warnings": {", w.level_source", englishOf},
		"api_weather_warnings_page": {", w.level_source", englishOf},
		"api_state_events_english":  {"select w.event, e.event", ", '" + englishFamily + "'"},
	} {
		if strings.Count(out[name], c[0]) != 1 {
			t.Fatalf("%s: %q is not once in the frozen statement", name, c[0])
		}
		out[name] = strings.Replace(out[name], c[0], c[0]+c[1], 1)
	}
	return out
}

// englishOf is the source of the English text joined as en, empty without one.
const englishOf = `, case when num_nonnulls(en.en_headline, en.en_description, en.en_instruction, en.en_sha256) > 0 then '` + englishFamily + `' else '' end`

// weatherDomainsSeed plants, beside the seed's warnings, two motorway
// junctions (A96 960001 and 960005) and two warnings over them in force
// from 2101-12-31 23:00 at level 3 with event code 31, one with the DWD's
// English text of it and one whose English text is withdrawn, so every
// read finds a row: the lamp of a road, a stretch and a junction, the
// motorway's warnings, the English join, the Land's English events (their
// cell is a Gemeinde's, 808999001); and a Gemeinde cell whose area is a
// triangle, read at the corner of its box outside it.
var weatherDomainsSeed = []string{
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values ` +
		crossingPoint("A96", "1", "960001", "'Kreuz Neun'", "9.11", "null") + `, ` +
		crossingPoint("A96", "1", "960005", "'Kreuz Neun'", "9.101", "null"),
	crossingWarning("1", "9.11", "0.004"), crossingWarning("2", "9.101", "0.002"),
	`update public.weather_warnings set raw = jsonb_set(coalesce(raw, '{}'), '{properties}', coalesce(raw->'properties', '{}') || '{"EC_II": "31"}'),
	   source_feed = 'dwd_warnings', warncell_id = '808999001', published_at = '2101-12-31T22:00:00Z'
	 where id = (select max(id) from public.weather_warnings)`,
	`insert into vf_test.weather_warnings_en (source_id, source_feed, identifier, base_identifier, language, event, headline, description,
	   content_sha256, sent_at, valid_from, valid_to, warncell_ids, raw)
	 select 'dwd_warnings_en', 'dwd_warnings_en', 'parity-en-1', 'parity-en-1', 'en-GB', 'THUNDERSTORMS', 'Thunderstorms', 'Thunderstorms are expected.',
	   repeat('b', 64), w.published_at, w.valid_from, w.valid_to, array[w.warncell_id], '{"eventCodes": {"II": "31"}}'
	 from public.weather_warnings w where w.id = (select max(id) from public.weather_warnings)`,
	// the other planted warning ends a day later, and its English text is
	// withdrawn: none reads it
	`update public.weather_warnings set raw = jsonb_set(coalesce(raw, '{}'), '{properties}', coalesce(raw->'properties', '{}') || '{"EC_II": "31"}'),
	   source_feed = 'dwd_warnings', warncell_id = '808999001', published_at = '2101-12-31T22:00:00Z', valid_to = '2102-01-02T00:00:00Z'
	 where id = (select max(id) - 1 from public.weather_warnings)`,
	`insert into vf_test.weather_warnings_en (source_id, source_feed, identifier, base_identifier, language, event, headline,
	   content_sha256, sent_at, valid_from, valid_to, warncell_ids, raw, closed_at, closed_reason)
	 select 'dwd_warnings_en', 'dwd_warnings_en', 'parity-en-0', 'parity-en-0', 'en-GB', 'BLIZZARD', 'Withdrawn',
	   repeat('d', 64), w.published_at, w.valid_from, w.valid_to, array[w.warncell_id], '{"eventCodes": {"II": "31"}}', now(), 'withdrawn'
	 from public.weather_warnings w where w.id = (select max(id) - 1 from public.weather_warnings)`,
	// two open English texts of the other planted warning's issue and window
	// that are not its own: one of another event code, one of another cell
	`insert into vf_test.weather_warnings_en (source_id, source_feed, identifier, base_identifier, language, event, headline,
	   content_sha256, sent_at, valid_from, valid_to, warncell_ids, raw)
	 select 'dwd_warnings_en', 'dwd_warnings_en', 'parity-en-' || x.n, 'parity-en-' || x.n, 'en-GB', 'FROST', 'Not its own',
	   repeat(x.n::text, 64), w.published_at, w.valid_from, w.valid_to, array[c.cell], jsonb_build_object('eventCodes', jsonb_build_object('II', x.ii))
	 from public.weather_warnings w, (values (3, '22', null), (4, '31', '899999999')) x(n, ii, cell0),
	   lateral (select coalesce(x.cell0, w.warncell_id) cell) c
	 where w.id = (select max(id) - 1 from public.weather_warnings)`,
	// an English text no warning matches: its event code is another
	`insert into vf_test.weather_warnings_en (source_id, source_feed, identifier, base_identifier, language, event, headline,
	   content_sha256, sent_at, valid_from, valid_to, warncell_ids, raw)
	 select 'dwd_warnings_en', 'dwd_warnings_en', 'parity-en-2', 'parity-en-2', 'en-GB', 'FROST', 'Frost',
	   repeat('c', 64), w.published_at, w.valid_from, w.valid_to, array[w.warncell_id], '{"eventCodes": {"II": "22"}}'
	 from public.weather_warnings w where w.id = (select max(id) from public.weather_warnings)`,
	// a Gemeinde cell whose area is a triangle: the corner of its box
	// outside it is not in the cell
	`insert into public.weather_warnings overriding system value
	 select (jsonb_populate_record(null::public.weather_warnings, to_jsonb(w) || jsonb_build_object(
	   'id', w.id + 1, 'version', w.version + 100, 'warncell_id', '808999002', 'area_desc', 'Dreieck', 'last_seen_at', '2102-01-01T00:00:00Z',
	   'area', st_multi(st_geomfromtext('POLYGON((10 48, 10.2 48, 10 48.2, 10 48))', 4326))::geography))).*
	 from public.weather_warnings w where w.id = (select max(id) from public.weather_warnings)`,
}

// weatherDomainsNow is an instant the planted warnings are in force at.
var weatherDomainsNow = time.Date(2102, 1, 1, 0, 10, 0, 0, time.UTC)

// weatherDomainsCases are the arguments of the statements no parity set
// names (namedCases): every family, the German, the English and none; the
// seed's starts and the planted warnings' instant; the planted road and its
// junctions; and each Land a warning's cell names, Germany and none.
func weatherDomainsCases(t *testing.T, ctx context.Context, c *pgx.Conn, name string) [][]any {
	t.Helper()
	fams := column(t, ctx, c, `select distinct source_feed from public.weather_warnings order by 1`)
	famSets := [][]string{append(slices.Clone(fams), englishFamily), {"dwd_warnings"}, {englishFamily}, {}}
	rows, _ := c.Query(ctx, `select distinct t from (select valid_from + interval '1 minute' t from public.weather_warnings
	  union all select $1::timestamptz union all select now()) x order by 1`, weatherDomainsNow)
	times, err := pgx.CollectRows(rows, pgx.RowTo[time.Time])
	if err != nil {
		t.Fatal(err)
	}
	lands := column(t, ctx, c, `select distinct substr(warncell_id, 2, 2) from public.weather_warnings
	  union select 'de' union select '99' order by 1`)
	var out [][]any
	for _, f := range famSets {
		for _, at := range times {
			switch name {
			case "api_crossing_lamp_warnings":
				out = append(out, []any{f, at, []string{"A96", "A96", "A97"}, []int32{960001, 960005, 960001}, 2000.0})
			case "api_feeding_holdings":
				out = append(out, []any{at})
			case "api_lamp_warnings_road_stretch":
				out = append(out, []any{f, at, "A96", []int32{960001}}, []any{f, at, "A96", []int32{960001, 960005}})
			case "api_motorway_warnings":
				out = append(out, []any{f, at, "A96", at.Add(24 * time.Hour), int64(10)}, []any{f, at, "A96", at, int64(1)})
			case "api_national_weather":
				out = append(out, []any{f, at})
			case "api_state_events_english":
				for _, l := range lands {
					out = append(out, []any{f, at, l})
				}
			default:
				t.Fatalf("no cases for %s", name)
			}
		}
	}
	return out
}

// nearEdgeCases are the planted square at 9.11, 48.7 (half side 0.004
// degrees) read from about 4 km east and north of its edge, within 4.05 km
// and within 3.5 km: the box the area is first tested against must hold
// every area the distance does, in both directions, at this latitude.
func nearEdgeCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	t.Helper()
	fams := append(column(t, ctx, c, `select distinct source_feed from public.weather_warnings order by 1`), englishFamily)
	var out [][]any
	for _, p := range [][2]float64{{48.7, 9.11 + 0.004 + 4000/(111320*0.66)}, {48.7 + 0.004 + 4000.0/111200, 9.11}} {
		for _, r := range []float64{4050, 3500} {
			out = append(out, []any{fams, weatherDomainsNow, p[0], p[1], r})
		}
	}
	return out
}

// englishFamily is the DWD's English warnings' family.
const englishFamily = "dwd_warnings_en"

// TestWeatherReadsAnswerAsThePlatformTablesDid: every statement that read
// the platform's warnings answers, from the domain tables, the rows
// the frozen statement answers from the platform's, in order, for every
// case, under a custom and a generic plan; the warnings of both tables are
// one set (the seed writes each platform row to the domain table, as
// its writer holds it). Each statement answers a row in some case.
//
// Which statements read the domain tables is checked on every run; the
// comparison of their rows is the parity step's (-args -parity, a shard of
// its own), as every other frozen statement's: its cases are thousands per
// statement (api_weather_warnings_page 6178, each three reads under each
// key), each read under a millisecond and no slower than the frozen one's,
// but their sum is tens of seconds, which no test of the integration step
// may take (TST-012).
func TestWeatherReadsAnswerAsThePlatformTablesDid(t *testing.T) {
	frozen := weatherPlatformReads(t)
	byName := map[string]store.NamedRead{}
	for _, r := range store.NamedReads() {
		byName[r.Name] = r
	}
	// Every statement the switch changed has its frozen reading, and no
	// other: a frozen statement that is now the same proves nothing.
	for _, name := range slices.Sorted(maps.Keys(frozen)) {
		r, ok := byName[name]
		if !ok {
			t.Fatalf("no named statement %s", name)
		}
		if r.SQL == frozen[name] {
			t.Errorf("%s reads as it did: nothing to compare", name)
		}
		if strings.Contains(r.SQL, "public.weather_warnings") || strings.Contains(r.SQL, "weather_warning_english") ||
			strings.Contains(r.SQL, "from weather_warnings") || strings.Contains(r.SQL, "join weather_warnings") {
			t.Errorf("%s still reads the platform's warnings", name)
		}
	}
	for _, r := range store.NamedReads() {
		if _, ok := frozen[r.Name]; !ok && (strings.Contains(r.SQL, "weather_warning") && !strings.Contains(r.SQL, "domains.weather_warnings")) {
			t.Errorf("%s reads the platform's warnings and has no frozen reading", r.Name)
		}
	}
	if !store.ParityOn() {
		t.Skip("the rows are compared in the parity step's set (-args -parity)")
	}
	_, cp := private(t, weatherDomainsSeed...)
	for _, name := range slices.Sorted(maps.Keys(frozen)) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), setupBound)
			defer cancel()
			c, err := pgx.Connect(ctx, cp.ReaderURL)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close(context.WithoutCancel(ctx)) }()
			var argSets [][]any
			if cases, ok := namedCases[name]; ok {
				argSets = cases(t, ctx, c)
			} else {
				argSets = weatherDomainsCases(t, ctx, c, name)
			}
			if name == "api_weather_cell_at" {
				argSets = append(argSets, []any{append(column(t, ctx, c, `select distinct source_feed from public.weather_warnings order by 1`), englishFamily), 48.17, 10.17})
			}
			if name == "api_lamp_warnings_near" {
				argSets = append(argSets, nearEdgeCases(t, ctx, c)...)
			}
			matched := 0
			for _, own := range []string{"off", "on"} {
				tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec(ctx, store.ReadSettings); err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec(ctx, "select set_config('viafrei_api.own_key', $1, true)", own); err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Conn().Prepare(ctx, name, byName[name].SQL); err != nil {
					t.Fatal(err)
				}
				if own == "off" && len(argSets) > 0 {
					if err := settlesGeneric(ctx, tx, name, argSets[0]); err != nil {
						t.Error(err)
					}
				}
				for _, args := range argSets {
					matched += parityCase(t, tx, name, frozen[name], own, args)
				}
				_ = tx.Rollback(ctx)
			}
			if matched == 0 {
				t.Error("no case answered a row: the parity proves nothing")
			}
		})
	}
}
