// Package answerseed is, for tests alone, how the sources of the older store
// are answered: the rows the database's own release seeds, which are the lists
// the code held before a source could state them.
package answerseed

import (
	_ "embed"
	"encoding/json"
	"maps"
	"slices"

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
		out = append(out, answers.Registered{Source: name, Answers: r.Answers, MayTranslate: r.MayTranslate, Rows: lorryRows[name]})
	}
	return out
}

// lorryRows are the kinds of rows of the lorry sources: a register read finds
// them in the tables, which a unit test has not.
var lorryRows = map[string][]string{
	"lorry_sevas_nrw": {"lorry:sevas"}, "lorry_ivm_vorrangnetz": {"lorry:ivm"}, "lorry_ivm_beschilderung": {"lorry:ivm"},
	"lorry_hb_durchfahrtshoehen": {"lorry:hb"}, "lorry_hb_fuehrungshoehen": {"lorry:hb"}, "lorry_koeln_verbindungen": {"lorry:city"},
	"lorry_koeln_beschraenkungen": {"lorry:city"}, "lorry_dresden_verbotszonen": {"lorry:city"}, "lorry_dresden_vorrangrouten": {"lorry:city"},
	"lorry_hh_gst_netz": {"lorry:city"}, "lorry_bast_langlkw": {"lorry:long"}, "lorry_hh_langlkw": {"lorry:long"},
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
