// Package answerseed is, for tests alone, how the sources of the older store
// are answered: the rows the database's own release seeds, which are the lists
// the code held before a source could state them.
package answerseed

import (
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

//go:embed seed.json
var seedJSON []byte

type row struct {
	Answers      json.RawMessage `json:"answers"`
	MayTranslate bool            `json:"may_translate"`
}

func rows() map[string]row {
	var out map[string]row
	if err := json.Unmarshal(seedJSON, &out); err != nil {
		panic("answerseed: " + err.Error())
	}
	return out
}

// Registered are the seeded sources, by name.
func Registered() []answers.Registered {
	all := rows()
	out := make([]answers.Registered, 0, len(all))
	for _, name := range slices.Sorted(maps.Keys(all)) {
		r := all[name]
		out = append(out, answers.Registered{Source: name, Answers: r.Answers, MayTranslate: r.MayTranslate, Rows: tableRows[name], Older: true, MayBeNamed: true})
	}
	for _, name := range slices.Sorted(maps.Keys(tableRows)) {
		if _, seeded := all[name]; !seeded {
			out = append(out, answers.Registered{Source: name, MayTranslate: true, Rows: tableRows[name], MayBeNamed: true})
		}
	}
	return out
}

// tableRows are the kinds of rows of the sources no fact names an answer of: a
// register read finds them in the tables, which a unit test has not.
var tableRows = map[string][]string{
	"bb_grenzuebergaenge": {"border_crossing"}, "hh_bedarfsumleitungen": {"motorway_detour"}, "bw_bedarfsumleitungen": {"motorway_detour"},
	"hh_verkehrskameras": {"webcam"}, "los_nrw": {"measured_traffic"}, "los_nrw_sites": {"measured_traffic"}, "los_nrw_lanes": {"measured_lanes"},
	"los_nrw_lane_sites": {"measured_lanes"}, "openstation_netex": {"station_platform"}, "dwd_road_catalogue": {"road_weather_station"},
	"lorry_sevas_nrw": {"lorry:sevas"}, "lorry_ivm_vorrangnetz": {"lorry:ivm"}, "lorry_ivm_beschilderung": {"lorry:ivm"},
	"lorry_hb_durchfahrtshoehen": {"lorry:hb"}, "lorry_hb_fuehrungshoehen": {"lorry:hb"}, "lorry_koeln_verbindungen": {"lorry:city"},
	"lorry_koeln_beschraenkungen": {"lorry:city"}, "lorry_dresden_verbotszonen": {"lorry:city"}, "lorry_dresden_vorrangrouten": {"lorry:city"},
	"lorry_hh_gst_netz": {"lorry:city"}, "lorry_bast_langlkw": {"lorry:long"}, "lorry_hh_langlkw": {"lorry:long"},
}

// seedRows are the seeded sources as rows v (key, value) of a statement.
func seedRows() string {
	return `jsonb_each('` + strings.ReplaceAll(string(seedJSON), "'", "''") + `'::jsonb) v`
}

// SQL writes the seeded values into the register of a test database, as the
// configuration's own writer does in production.
func SQL() string {
	return `update public.source_register r
   set answers = v.value -> 'answers', may_translate = (v.value ->> 'may_translate')::boolean
  from ` + seedRows() + `
  join public.contract_sources s on s.source_ref = v.key
 where r.source_id = s.register_id;`
}

// SourcesSQL registers the seeded sources only, or every one without only,
// whose row the register of a test database has (register, else the source's
// own name) and that no fixture registered, and writes their values (SQL): a
// test of the whole register reads it as in production.
func SourcesSQL(only ...string) string {
	where := ""
	if len(only) > 0 {
		where = ` where v.key in ('` + strings.Join(only, "', '") + `')`
	}
	return `select vf_test.seed_older(v.key, coalesce(v.value ->> 'register', v.key)) from ` + seedRows() + where + `;
` + SQL()
}

// Set is the set of the seeded sources and of more.
func Set(more ...answers.Registered) *answers.Set {
	if _, wrong := answers.NewSet(Registered()); len(wrong) > 0 {
		panic("answerseed: the seed is not of its form")
	}
	s, _ := answers.NewSet(append(Registered(), more...))
	return s
}

// Use answers by the seeded sources and more, as a process that has read its
// register.
func Use(more ...answers.Registered) { answers.Use(Set(more...)) }
