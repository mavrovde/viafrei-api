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
