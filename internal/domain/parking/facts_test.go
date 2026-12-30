package parking_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func said[T any](v *T) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprint(*v)
}

// TestTheFactsOfASiteAsStored: hours, fee, longest stay, note and address in
// every form they are stored in; what is not stated stays so, never no.
func TestTheFactsOfASiteAsStored(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	read := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	for _, c := range []struct{ opening, address, want string }{
		{``, ``, "hours - fee - stay - note - address -"},
		{`null`, `[]`, "hours - fee - stay - note - address -"},
		{`{"opening_hours": "24/7", "max_stay": "13:00"}`, `{"text": "Horster Straße, 46240 Bottrop"}`, "hours 24/7 fee - stay 13:00=780 note - address - - - - Horster Straße, 46240 Bottrop"},
		{`{"text": "Mo-Sa 7-20 Uhr"}`, `{"street": "Lange Reihe", "houseNumber": "2", "entrance": "Hof"}`, "hours Mo-Sa 7-20 Uhr fee - stay - note - address Lange Reihe 2 - - -"},
		{`{"text": "Keine Angaben"}`, `{"stop": "Ost Bf", "locality": "Duisburg"}`, "hours - fee - stay - note - address - - - Duisburg -"},
		{`{"hours": "Mo-Fr 0 bis 24 Uhr", "fees": "10 € ab 16 Uhr", "max_stay": "unbegrenzt", "note": "vor dem Postgebäude"}`, `{"city": "Fließem", "postcode": "54636", "house_number": "20", "street": "Auf Risch"}`,
			"hours Mo-Fr 0 bis 24 Uhr fee true 10 € ab 16 Uhr/- stay unbegrenzt=unlimited note vor dem Postgebäude address Auf Risch 20 54636 Fließem -"},
		{`{"fees": "kostenlos", "max_stay": "15 min"}`, ``, "hours - fee false kostenlos/- stay 15 min=15 note - address -"},
		{`{"fees": "gebührenpflichtig", "max_stay": "2 Stunden"}`, ``, "hours - fee true gebührenpflichtig/- stay 2 Stunden=120 note - address -"},
		{`{"fees": "Kurzzeit 3,0 Cent je Minute", "max_stay": "3 Tage"}`, ``, "hours - fee true Kurzzeit 3,0 Cent je Minute/- stay 3 Tage=4320 note - address -"},
		{`{"fee_hours": "Mo-Fr 08:00-20:00", "max_stay": "bis abends"}`, ``, "hours - fee true -/Mo-Fr 08:00-20:00 stay bis abends=- note - address -"},
		{`{"fees": "0,00 €"}`, ``, "hours - fee false 0,00 €/- stay - note - address -"},
		{`{"fees": "EUR 0"}`, ``, "hours - fee false EUR 0/- stay - note - address -"},
		{`{"fees": "0 €"}`, ``, "hours - fee false 0 €/- stay - note - address -"},
		{`{"fees": "nicht gebührenpflichtig"}`, ``, "hours - fee false nicht gebührenpflichtig/- stay - note - address -"},
		{`{"fees": "0 € erste Stunde, dann 2 €"}`, ``, "hours - fee true 0 € erste Stunde, dann 2 €/- stay - note - address -"},
		// words that say both, or hours a fee is due in beside none
		{`{"fees": "0 € die erste Stunde"}`, ``, "hours - fee - 0 € die erste Stunde/- stay - note - address -"},
		{`{"fees": "nachts nicht gebührenpflichtig, sonst 2 €"}`, ``, "hours - fee - nachts nicht gebührenpflichtig, sonst 2 €/- stay - note - address -"},
		{`{"fees": "0 €", "fee_hours": "Mo-Fr 08:00-20:00"}`, ``, "hours - fee - 0 €/Mo-Fr 08:00-20:00 stay - note - address -"},
		{`{"fees": "siehe Aushang", "fee_hours": "Mo-Fr 08:00-20:00"}`, ``, "hours - fee true siehe Aushang/Mo-Fr 08:00-20:00 stay - note - address -"},
		{`{"fees": "siehe Aushang", "opening_hours": 24, "max_stay": null}`, ``, "hours - fee - siehe Aushang/- stay - note - address -"},
		// a person's detail is never given
		{`{"note": "Schranke: 0171 555 01 00", "fees": "wart@example.org"}`, ``, "hours - fee - stay - note - address -"},
	} {
		f := parking.Facts{ReadAt: &read}
		f.ReadFacts([]byte(c.opening), []byte(c.address))
		hours, fee, stay, address := "-", "-", "-", "-"
		if f.Hours != nil {
			hours = f.Hours.Text
			if f.Hours.AsOf != &read {
				t.Errorf("%s: hours of no time", c.opening)
			}
		}
		if f.Fee != nil {
			fee = said(f.Fee.Charged) + " " + said(f.Fee.Text) + "/" + said(f.Fee.Hours)
		}
		if s := f.MaxStay; s != nil {
			stay = s.Text + "=" + said(s.Minutes)
			if s.Unlimited {
				stay = s.Text + "=unlimited"
			}
		}
		if a := f.Address; a != nil {
			address = said(a.Street) + " " + said(a.Number) + " " + said(a.Postcode) + " " + said(a.Place) + " " + said(a.Text)
		}
		if got := fmt.Sprintf("hours %s fee %s stay %s note %s address %s", hours, fee, stay, said(f.Note), address); got != c.want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.opening, c.address, got, c.want)
		}
	}
}
