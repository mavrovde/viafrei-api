package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestParkingFactsAreAnswered: a site's hours with their state and its end,
// fee, longest stay, note, address and spaces, each with the time of its
// source; what is not stated is null, never no.
func TestParkingFactsAreAnswered(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	at := time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC) // a Monday
	stated := parking.Facts{UpdatedAt: &fixedNow, ReadAt: &fixedNow}
	none := 0
	stated.CapacityTotal, stated.CapacityDisabled = ip(120), &none
	stated.ReadFacts(placefacts.Columns{}, []byte(`{"opening_hours": "Mo-Su 06:00-01:00; PH off", "fees": "10 EUR", "fee_hours": "Mo-Fr 08:00-20:00", "max_stay": "13:00", "note": "vor dem Bahnhof"}`),
		[]byte(`{"street": "Lange Reihe", "house_number": "2", "text": "Lange Reihe 2"}`))
	var silent parking.Facts
	silent.ReadFacts(placefacts.Columns{}, nil, []byte(`{"text": "Am Markt"}`))
	f := everyAnswer()
	f.parking = features.Answer[parking.Site]{At: at, Families: []provenance.Family{transitFamily},
		Items: []parking.Site{{ID: "p:1", Family: "f1", Kind: parking.KindGarage, Location: geo.Point{Lat: 50, Lon: 8}, Facts: stated},
			{ID: "p:2", Family: "f1", Kind: parking.KindLot, Location: geo.Point{Lat: 50, Lon: 8}, Facts: silent}}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/parking-options?at=50,8", bearer)
	var body struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK || len(body.Data) != 2 {
		t.Fatalf("%d %v: %s", w.Code, err, w.Body.String())
	}
	const until = "2026-03-30T23:00:00Z" // one o'clock at night in Berlin
	for i, wants := range [][]string{
		{`"openingState":"open"`, `"openUntil":"` + until + `"`, `"opensAt":null`,
			`"openingHours":{"alwaysOpen":false,"times":[{"weekdays":["monday","tuesday","wednesday","thursday","friday","saturday","sunday"],"publicHolidays":false,"from":"06:00","to":"01:00"}],"publicHolidays":"closed","exceptions":[],"text":"Mo-Su 06:00-01:00; PH off"}`,
			`"fee":{"charged":true,"text":"10 EUR","hours":"Mo-Fr 08:00-20:00","condition":null}`, `"maxStay":{"minutes":780,"unlimited":false,"text":"13:00"}`, `"note":"vor dem Bahnhof"`,
			`"address":{"street":"Lange Reihe","number":"2","postcode":null,"place":null}`, `"addressText":"Lange Reihe 2"`, `"capacityTotal":120`, `"capacityDisabled":0`,
			`"factsUpdatedAt":"` + fixedNow.Format(time.RFC3339) + `"`, `"factsReadAt":"` + fixedNow.Format(time.RFC3339) + `"`},
		{`"openingState":"unknown"`, `"openUntil":null`, `"openingHours":null`, `"fee":null`, `"maxStay":null`, `"note":null`, `"address":null`, `"addressText":"Am Markt"`,
			`"capacityTotal":null`, `"capacityDisabled":null`, `"factsUpdatedAt":null`, `"factsReadAt":null`},
	} {
		for _, want := range wants {
			if !strings.Contains(string(body.Data[i]), want) {
				t.Errorf("site %d lacks %s: %s", i, want, body.Data[i])
			}
		}
	}
}
