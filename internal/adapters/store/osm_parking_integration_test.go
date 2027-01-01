//go:build integration

package store_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A name is asked a rule's pattern only where it holds a stem of it, and whether
// a car park is closed is told by the numbers of the rules: both say what the
// patterns alone say, each rule's and all of a sort in one, in any case and
// beside every kind of access tag.
func TestACarParksRuleIsWhatThePatternsSay(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "NFR-PERF-001")
	names := []string{"", "Parkplatz", "Parkhaus Mitte", "Konradplatz", "Besucherparkplatz", "Gäste", "Parkplatz für Gäste", "Kundenparkplatz Rathaus", "Urkundenstelle",
		"Patienten", "Anwohnerparkplatz", "Bewohner und Besucher", "Vermieter", "Mieter-Stellplatz", "Mitarbeiterparplatz", "Besucher und Mitarbeiter", "Lehrer", "Lehrkräfte",
		"Werkstatt für behinderte Menschen", "Behindertenparkplatz", "Rollstuhlfahrer", "An der Feuerwehr", "Feuerwehrparkplatz", "Parkplatz für die Polizei", "Einsatzkräfte",
		"Alarmparkplatz", "Reserviert", "Nur für Mitglieder", "nicht für Kunden", "Schülerparkplatz", "Studentenwerk", "Motorradparkplatz", "Zweirad", "Dauerparker", "Privat",
		"Privatparkplatz", "Privatklinik", "Privater Parkplatz", "Pkw", "Pkw und Busparkplatz", "Jelbi", "Carsharing", "Taxi", "Elterntaxi", "Dienstwagen", "Lkw-Parkplatz",
		"Bus", "Busparkplatz", "Reisebusse", "Am Busbahnhof", "Wohnmobilhafen", "Wohnmobile", "Fahrräder", "Fahrradstation", "Radhaus", "Velo", "Bike + Ride", "Bikestation", "P'Haus",
		"Nur Angestellte", "Parkplatz für Bedienstete", "Beschäftigte der Klinik", "Personalparkplatz", "Betriebsangehörige", "Studierende der Hochschule", "Studierendenwerk"}
	oneOf := func(keep func(parking.OSMNameRule) bool) string {
		var words []string
		for _, r := range parking.OSMNameRules {
			if keep(r) {
				words = append(words, "("+r.Pattern+")")
			}
		}
		return "o.name ~* " + quotedText(strings.Join(words, "|"))
	}
	rows, values := make([]string, len(parking.OSMNameRules)), map[bool][]string{}
	for i, r := range parking.OSMNameRules {
		rows[i] = "(" + strconv.Itoa(i+1) + ", " + quotedText(r.Pattern) + ")"
	}
	for v, a := range parking.OSMAccessValues {
		values[a.Closed] = append(values[a.Closed], quotedText(v))
	}
	stated := func(closed bool) string {
		return `array(select lower(btrim(v)) from unnest(string_to_array(o.access, ';')) v) && array[` + strings.Join(values[closed], ",") + `]`
	}
	wantNames := `array(select r.n from (values ` + strings.Join(rows, ", ") + `) r(n, p) where o.name ~* r.p order by r.n)::int[]`
	wantClosed := `coalesce(` + stated(true) + ` and not ` + stated(false) + `, false)
  or coalesce((` + oneOf(func(r parking.OSMNameRule) bool { return r.Who != "" && !r.Opens() && r.Who != parking.WhoPrivate }) +
		` or (not coalesce(` + stated(true) + ` or ` + stated(false) + `, false) and ` + oneOf(func(r parking.OSMNameRule) bool { return r.Who == parking.WhoPrivate }) + `))
    and not ` + oneOf(func(r parking.OSMNameRule) bool { return r.Who != "" && r.Opens() }) + `, false)
  or coalesce(` + oneOf(func(r parking.OSMNameRule) bool { return r.Vehicle != "" && !r.Opens() }) + ` and not ` +
		oneOf(func(r parking.OSMNameRule) bool { return r.Vehicle != "" && r.Opens() }) + `, false)`
	gotNames, gotClosed := store.OSMParkingRule()

	_, cp := private(t)
	conn, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(bounded(t)) }()
	res, _ := conn.Query(bounded(t), `
select coalesce(o.name, '(none)'), coalesce(o.access, '(none)'), `+gotNames+`, `+wantNames+`, `+gotClosed+`, `+wantClosed+`
from (select n.name, a.access
      from (select n from unnest($1::text[]) n union all select upper(n) from unnest($1::text[]) n union all select null) n(name)
      cross join unnest(array[null, '', 'yes', 'private', 'customers; Private', 'designated', 'hgv']::text[]) a(access)) o`, names)
	var (
		name, access    string
		got, want       []int
		closed, closing bool
		ruled, shut     int
		matched         = make([]bool, len(parking.OSMNameRules)+1)
	)
	if _, err := pgx.ForEachRow(res, []any{&name, &access, &got, &want, &closed, &closing}, func() error {
		if len(got) != len(want) || closed != closing {
			t.Errorf("%q access %q: rules %v closed %t, want %v %t", name, access, got, closed, want, closing)
		}
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				t.Errorf("%q: rules %v, want %v", name, got, want)
			}
		}
		if len(got) > 0 {
			ruled++
		}
		for _, n := range want {
			matched[n] = true
		}
		if closed {
			shut++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if ruled < 400 || shut < 200 {
		t.Errorf("only %d names with a rule and %d closed: the comparison says little", ruled, shut)
	}
	for i, r := range parking.OSMNameRules {
		if !matched[i+1] {
			t.Errorf("no name of this test matches rule %d (%s): its stem is not compared", i+1, r.Pattern)
		}
	}
}

// quotedText is s as SQL text.
func quotedText(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
