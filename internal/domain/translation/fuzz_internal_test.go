package translation

import "testing"

// FuzzLoadTables (TEST-006, TST-016): the road text tables are read by
// loadTables: any bytes read without a crash, to tables or an error, never
// both, never neither.
func FuzzLoadTables(f *testing.F) {
	for _, s := range []string{string(roadtextJSON), `{}`, `{`, `{"valueRe": {"N": "("}}`,
		`{"valueRe": {"N": "\\d"}, "phrases": [{"key": "closed", "de": ["{v:N} gesperrt"]}], "packs": {}}`,
		`{"phrases": [{"key": "x", "de": ["{v:Q} y"]}]}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		tb, err := loadTables(raw)
		if (tb == nil) == (err == nil) {
			t.Fatalf("%q: tables %v, error %v", raw, tb != nil, err)
		}
	})
}

// FuzzParseDateTime (TEST-006, TST-016): a date or time value of a
// message is read by parseDateTime, as the platform's: any text reads
// without a crash, and a value read holds a date or a time.
func FuzzParseDateTime(f *testing.F) {
	for _, s := range []string{"12.10.2026 05:00 Uhr", "ca. 20.00 Uhr", "31.13.", "25:70", "", "12.10.", "Sa 25.10., 20:00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if v, ok := parseDateTime(text); ok && v.date == nil && v.time == nil {
			t.Fatalf("%q: read as neither a date nor a time", text)
		}
	})
}
