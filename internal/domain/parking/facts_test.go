package parking_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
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
		f.ReadFacts(placefacts.Columns{}, []byte(c.opening), []byte(c.address))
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

// TestAFactIsReadFromItsNewHomeFirst: the rows of a source before it moves its
// facts out of opening, after it, and in between, each fact in turn. The old key
// is read only where the new home is empty.
func TestAFactIsReadFromItsNewHomeFirst(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	const old = `{"opening_hours": "24/7", "fees": "1 €", "fee_hours": "Mo-Sa 07:00-20:00", "max_stay": "02:00", "url": "https://example.org/old"}`
	col := func(v string) *string { return &v }
	type cols = placefacts.Columns
	for name, c := range map[string]struct {
		cols    cols
		opening string
		want    string
	}{
		"nothing":                    {cols{}, ``, "- | - | - | - | - -"},
		"before":                     {cols{}, old, "24/7 | true 1 € Mo-Sa 07:00-20:00 - | 02:00=120 | https://example.org/old | - -"},
		"before, free":               {cols{}, `{"fees": "kostenlos"}`, "- | false kostenlos - - | - | - | - -"},
		"before, no web page":        {cols{}, `{"url": "www.example.org"}`, "- | - | - | - | - -"},
		"before, a person's address": {cols{}, `{"url": "https://example.org/wart@example.org"}`, "- | - | - | - | - -"},
		"after": {cols{Fee: col("yes"), PriceText: col("2 €"), Website: col("https://example.org/"), Kind: []byte(`{"max_stay_min": 780, "capacity": 7, "capacity_disabled": 0}`)},
			`{"opening_hours": "24/7"}`, "24/7 | true 2 € - - | 780 min=780 | https://example.org/ | 7 0"},
		"after, free":          {cols{Fee: col("no")}, ``, "- | false - - - | - | - | - -"},
		"after, charged hours": {cols{Fee: col("yes @ (Mo-Fr 07:00-20:00; Sa 07:00-16:00)")}, ``, "- | true - Mo-Fr 07:00-20:00; Sa 07:00-16:00 - | - | - | - -"},
		"after, a price alone": {cols{PriceText: col("2,00 EUR für 1 Tag")}, ``, "- | true 2,00 EUR für 1 Tag - - | - | - | - -"},
		"after, any stay":      {cols{Kind: []byte(`{"max_stay": "none"}`)}, ``, "- | - | unlimited=unlimited | - | - -"},
		"both": {cols{OpeningHours: col("Mo-Fr 08:00-18:00"), Fee: col("no"), PriceText: col("frei"), Website: col("https://example.org/"), Kind: []byte(`{"max_stay_min": 30}`)},
			old, "Mo-Fr 08:00-18:00 | - frei Mo-Sa 07:00-20:00 - | 30 min=30 | https://example.org/ | - -"},
		"mixed, no fee beside an old price":     {cols{Fee: col("no")}, `{"fees": "2 EUR/h"}`, "- | - 2 EUR/h - - | - | - | - -"},
		"mixed, no fee beside old hours":        {cols{Fee: col("no")}, `{"fee_hours": "Mo-Fr 08:00-20:00"}`, "- | - - Mo-Fr 08:00-20:00 - | - | - | - -"},
		"mixed, no fee beside an old free word": {cols{Fee: col("no")}, `{"fees": "kostenlos"}`, "- | false kostenlos - - | - | - | - -"},
		"after, no fee beside a price":          {cols{Fee: col("no"), PriceText: col("1,50 €")}, ``, "- | - 1,50 € - - | - | - | - -"},
		"mixed, fee moved":                      {cols{Fee: col("yes")}, old, "24/7 | true 1 € Mo-Sa 07:00-20:00 - | 02:00=120 | https://example.org/old | - -"},
		"mixed, price moved":                    {cols{PriceText: col("siehe Aushang")}, old, "24/7 | true siehe Aushang Mo-Sa 07:00-20:00 - | 02:00=120 | https://example.org/old | - -"},
		"mixed, a condition":                    {cols{Fee: col("yes @ (stay > 2 hours)")}, old, "24/7 | - 1 € - yes @ (stay > 2 hours) | 02:00=120 | https://example.org/old | - -"},
		// a fee that says nothing, or holds a person's detail, is none stated
		"an empty fee":              {cols{Fee: col("")}, ``, "- | - | - | - | - -"},
		"an empty fee, old facts":   {cols{Fee: col("")}, old, "24/7 | true 1 € Mo-Sa 07:00-20:00 - | 02:00=120 | https://example.org/old | - -"},
		"a blank fee, old facts":    {cols{Fee: col(" ")}, old, "24/7 | true 1 € Mo-Sa 07:00-20:00 - | 02:00=120 | https://example.org/old | - -"},
		"a person's fee, old facts": {cols{Fee: col("wart@example.org")}, old, "24/7 | true 1 € Mo-Sa 07:00-20:00 - | 02:00=120 | https://example.org/old | - -"},
		"a person's fee, a price":   {cols{Fee: col("0171 5550100"), PriceText: col("2 €")}, `{"fee_hours": "Mo-Sa 07:00-20:00"}`, "- | true 2 € Mo-Sa 07:00-20:00 - | - | - | - -"},
		"nothing but blanks":        {cols{OpeningHours: col(" "), Phone: col(" "), Website: col(" "), Wheelchair: col(" "), Fee: col(" "), PriceText: col(" "), Payment: []byte(` `), Kind: []byte(` `)}, ` `, "- | - | - | - | - -"},
		// hours a fee is due in say the same before, during and after their move
		"fee hours, before": {cols{}, `{"fee_hours": "Mo-Fr 08:00-20:00; Sa 08:00-14:00; PH off"}`, "- | true - Mo-Fr 08:00-20:00; Sa 08:00-14:00; PH off - | - | - | - -"},
		"fee hours, during": {cols{Fee: col("yes @ (Mo-Fr 08:00-20:00; Sa 08:00-14:00; PH off)")}, `{"fee_hours": "Mo-Fr 08:00-20:00; Sa 08:00-14:00; PH off"}`,
			"- | true - Mo-Fr 08:00-20:00; Sa 08:00-14:00; PH off - | - | - | - -"},
		"fee hours, after":      {cols{Fee: col("yes @ (Mo-Fr 08:00-20:00; Sa 08:00-14:00; PH off)")}, ``, "- | true - Mo-Fr 08:00-20:00; Sa 08:00-14:00; PH off - | - | - | - -"},
		"mixed, stay moved":     {cols{Kind: []byte(`{"max_stay_min": 30}`)}, old, "24/7 | true 1 € Mo-Sa 07:00-20:00 - | 30 min=30 | https://example.org/old | - -"},
		"mixed, web page moved": {cols{Website: col("https://example.org/")}, old, "24/7 | true 1 € Mo-Sa 07:00-20:00 - | 02:00=120 | https://example.org/ | - -"},
	} {
		f := parking.Facts{}
		f.ReadFacts(c.cols, []byte(c.opening), nil)
		hours, fee, stay := "-", "-", "-"
		if f.Hours != nil {
			hours = f.Hours.Text
		}
		if p := f.Fee; p != nil {
			fee = strings.Join([]string{said(p.Charged), said(p.Text), said(p.Hours), said(p.Condition)}, " ")
		}
		if s := f.MaxStay; s != nil {
			stay = s.Text + "=" + said(s.Minutes)
			if s.Unlimited {
				stay = s.Text + "=unlimited"
			}
		}
		if got := strings.Join([]string{hours, fee, stay, said(f.Website), said(f.CapacityTotal) + " " + said(f.CapacityDisabled)}, " | "); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
	// a table's own column of spaces comes before the facts
	nine := 9
	f := parking.Facts{CapacityTotal: &nine}
	f.ReadFacts(placefacts.Columns{Kind: []byte(`{"capacity": 7}`)}, nil, nil)
	if *f.CapacityTotal != 9 {
		t.Errorf("spaces %d", *f.CapacityTotal)
	}
}
