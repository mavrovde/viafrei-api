package store

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// poiHolds is the text test of the place resolver's reads by name: the name
// holds the text $1, or the brand holds it as it was typed, $2. Its trigram
// indexes serve a text of three letters or more. A shorter one ("a1", "k") has
// no trigram, and the indexes answer such a pattern with every entry they hold:
// the whole table's, whatever town is asked about, so the read was cut at its
// deadline. The reads of a short text ask another index the same question.
const poiHolds = `(p.name_norm like '%' || $1::text || '%' or lower(p.brand) like '%' || lower($2::text) || '%')`

// poiHoldsTwo is poiHolds for a text of two letters: a name or brand holds it
// only when it is one of its two-letter parts, which the places' two-letter
// index holds (contract_bigrams, as poiShortIndexed reads it).
const poiHoldsTwo = `contract_bigrams(p.name_norm, lower(p.brand)) && array[$1::text, left(lower($2::text), 2)]
     and ` + poiHeld

// poiHeld is poiHolds by strpos, which no index serves: beside the short text's
// own index the planner must not take the trigram's again.
const poiHeld = `(strpos(p.name_norm, $1::text) > 0 or strpos(lower(p.brand), lower($2::text)) > 0)`

// poiHoldsOne is poiHolds for a text of one letter, under the reads' own floor:
// a name counts when the letter is a word of it, or when it is alike by
// the floor of 0.3 its caller asks for, which one letter reaches only as a word of its own
// (another word shares one trigram of its two and has two more itself: a
// quarter at most). %> finds those by the trigram index, and splits words
// where similarity does: "k-bbq" and "o.k." hold the word k.
const poiHoldsOne = `(p.name_norm %> $1::text or p.brand %> $2::text)
     and ` + poiHeld

// The reads by name in no town's tag, for a text of two letters and of one. A
// read by the town's tag has few places to look at and no use for them.
var (
	poiNearTwo      = poiShort("api_place_poi_near_two", poiNear, poiHoldsTwo)
	poiNearOne      = poiShort("api_place_poi_near_one", poiNear, poiHoldsOne)
	poiAnywhereTwo  = poiShort("api_place_poi_anywhere_two", poiAnywhere, poiHoldsTwo)
	poiAnywhereOne  = poiShort("api_place_poi_anywhere_one", poiAnywhere, poiHoldsOne)
	poiShortByRunes = map[string][2]stmt{places.PoiNear: {poiNearOne, poiNearTwo}, places.PoiAnywhere: {poiAnywhereOne, poiAnywhereTwo}}
)

// poiShort is the read of with the text test holds in place of poiHolds.
func poiShort(name string, of stmt, holds string) stmt {
	if strings.Count(of.SQL, poiHolds) != 1 {
		panic("store: " + of.Name + " does not hold the text test once")
	}
	return named(name, strings.Replace(of.SQL, poiHolds, holds, 1), of.Types...)
}

// poiStatement is the statement that answers read: a short text's own where
// there is one. Without the two-letter index in the database (schema_facts) a
// text of two letters is read as every other.
func (s *Store) poiStatement(ctx context.Context, tx pgx.Tx, read places.PoiRead) (stmt, error) {
	plain := poiStatements[read.Statement]
	short, ok := poiShortByRunes[read.Statement]
	if !ok {
		return plain, nil
	}
	text, _ := read.Args[0].(string)
	switch utf8.RuneCountInString(text) {
	case 1:
		return short[0], nil
	case 2:
		return s.pickBy(ctx, tx, &s.facts.bigrams, plain, short[1])
	}
	return plain, nil
}
