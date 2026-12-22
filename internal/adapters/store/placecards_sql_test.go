package store

import (
	"strings"
	"testing"
)

// The statements a place's cards wait for do no work their answer does not
// need: a city network's source ends at its first row within reach, and a
// parking family's first rule is looked for only once a rule that keeps
// rows back matches it. Their rows are asserted on their own (the parity of
// api_lorry_place_city, TestTheKeptParkingFamiliesAreThoseTheirFirstRuleGives).
func TestThePlaceCardsStatementsDoNoNeedlessWork(t *testing.T) {
	city := lorryPlaceSQL["city"]
	if !strings.Contains(city, "f = any($6::text[]) and (select true from ") || !strings.Contains(city, "$5::float8) limit 1)) as covered_") {
		t.Error("the city networks' covered sources are not asked one by one to their first row")
	}
	held := heldFamilies("$1")
	refusing, first := strings.Index(held, "not exists (select from contract_source_rules k where case when "+keepsBack), strings.Index(held, "order by k.priority limit 1")
	if refusing < 0 || first < refusing || strings.Count(held, "k.pattern") != 2 {
		t.Errorf("a parking family's first rule is looked for before a refusing rule matches: %s", held)
	}
}
