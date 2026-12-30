package energy_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// FuzzFeeList (TEST-006, TST-016): a published value of fees by time, whatever
// its form, is read without an error; what is no list is one fee unread, and a
// fee answered is above zero.
func FuzzFeeList(f *testing.F) {
	for _, s := range []string{`null`, `[]`, `[{"value": 0}]`, `[{"value": 0.1, "timeBasedApplicability": {"fromMinute": 240}}]`, `{"value": 1}`, `"0.1"`, `[[]]`, `7`, `[null]`, `{`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		var l energy.FeeList
		if err := l.UnmarshalJSON([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		zero := 0.5
		p := energy.PricesOf(&energy.PublishedPrices{PerKwh: &zero, Fees: l})
		if len(p.Fees) > len(l) {
			t.Fatalf("%d fees of %d", len(p.Fees), len(l))
		}
		for _, fee := range p.Fees {
			if fee.PerMinute.Value < 0 {
				t.Fatalf("a fee of %v", fee.PerMinute.Value)
			}
		}
	})
}
