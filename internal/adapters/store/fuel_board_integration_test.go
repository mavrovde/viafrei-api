//go:build integration

package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The board reads, per Land, the current stations first, cheapest E10, E5,
// then Diesel, then the dated ones newest first, at most three a Land with
// the Land's count; the stations of no Land last, under a Land of none
// (the board counts them, never lists them); each row's town places
// decoded on their own; never a closed station's price, a zero price, a
// retracted price or station.
func TestFuelBoardReadsTheBoardsRows(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	st, cp := private(t)
	plantFuelBoard(t, bounded(t), cp.OwnerURL)
	rows, err := st.FuelBoard(bounded(t), fuelBoardAt, 72*time.Hour, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		land := "-"
		if r.Land != nil {
			land = *r.Land
		}
		got = append(got, land+" "+*r.Name)
	}
	want := []string{"05 Drei", "05 Eins", "05 Zwei", "09 Sechs", "- Sieben", "- Acht"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("rows %q, want %q", got, want)
	}
	nw, by, none := rows[0], rows[3], rows[4]
	if nw.LandCount != 5 || !nw.Current || *nw.E10 != "1.709" || nw.E5 != nil || nw.TownPlaces != nil {
		t.Errorf("Drei %+v", nw)
	}
	if e := rows[1]; e.TownPlaces == nil || len(e.TownPlaces) != 0 || *e.E5 != "1.799" {
		t.Errorf("Eins %+v", e)
	}
	if by.Current || by.LandCount != 1 || len(by.TownPlaces) != 2 || by.TownPlaces[1] != (energy.FuelTown{AGS: "06412000", Name: "Frankfurt am Main"}) {
		t.Errorf("Sechs %+v", by)
	}
	if none.LandCount != 2 || !none.Current || rows[5].Current {
		t.Errorf("Sieben %+v", none)
	}
}

// The summary reads per grade, in code order, the cheapest current price
// with its station's words and Land (the lower price first, a tie the
// newer), the median of the current prices to the tenth of a cent with
// their count and window, and the newest price held at all; never a
// closed station's, a zero, a retracted price or a retracted station's,
// as today's fuel tile reads it.
func TestFuelSummaryReadsTheTilesFigures(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	st, cp := private(t)
	plantFuelBoard(t, bounded(t), cp.OwnerURL)
	rows, err := st.FuelSummary(bounded(t), fuelBoardAt, 30*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ago := func(s int) time.Time { return fuelBoardAt.Add(-time.Duration(s) * time.Second) }
	type fig struct {
		code, price, name, land, median string
		n                               int
		at, from, to, seen              time.Time
	}
	want := []fig{
		{"diesel", "1.659", "Zwei", "05", "1.659", 1, ago(120), ago(120), ago(120), ago(120)},
		{"e10", "1.709", "Drei", "05", "1.739", 3, ago(300), ago(300), ago(60), ago(60)},
		{"e5", "1.759", "Vier", "05", "1.799", 3, ago(600), ago(600), ago(30), ago(30)},
	}
	if len(rows) != len(want) {
		t.Fatalf("%d grades: %+v", len(rows), rows)
	}
	for i, w := range want {
		r := rows[i]
		if r.Product != w.code || r.Price == nil || *r.Price != w.price || *r.Name != w.name || *r.Land != w.land || *r.Median != w.median ||
			r.StationCount != w.n || !r.ObservedAt.Equal(w.at) || !r.WindowFrom.Equal(w.from) || !r.WindowTo.Equal(w.to) || !r.LastSeen.Equal(w.seen) {
			t.Errorf("%s: %+v", w.code, r)
		}
	}
	if d := rows[0]; d.Brand == nil || *d.Brand != "Beta" || *d.Street != "Musterweg" || *d.HouseNo != "02" || *d.Postcode != "99999" || *d.City != "Musterstadt" {
		t.Errorf("diesel's station %+v", d)
	}
	if rows[2].Brand != nil || rows[0].Label == "" || rows[0].Unit == "" {
		t.Errorf("words %+v", rows)
	}
	// A month on, nothing is current: every grade is listed with no figure
	// but the newest price held.
	rows, err = st.FuelSummary(bounded(t), fuelBoardAt.Add(720*time.Hour), 30*time.Minute)
	if err != nil || len(rows) != 3 || rows[1].Price != nil || rows[1].Median != nil || rows[1].StationCount != 0 || !rows[1].LastSeen.Equal(ago(60)) {
		t.Errorf("a month on: %+v %v", rows, err)
	}
}
