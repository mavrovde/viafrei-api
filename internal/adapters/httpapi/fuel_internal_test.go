package httpapi

import (
	"reflect"
	"strconv"
	"testing"
	"time"
)

// TestTheSiteFuelAllowanceIsTheRenderersCount pins the site allowance to the
// stations the current site renderer considers around a page
// (FUEL_STATIONS_CONSIDERED, 25), and the contract's maximum of limit to it:
// a change of either is a change of the data steward's ruling (api#345).
func TestTheSiteFuelAllowanceIsTheRenderersCount(t *testing.T) {
	if siteFuelLimit != 25 || fuelConsumerLimit != 10 || siteFuelRadiusM != 10000 {
		t.Fatalf("site %d, consumer %d, radius %d: want 25, 10, 10000", siteFuelLimit, fuelConsumerLimit, siteFuelRadiusM)
	}
	f, _ := reflect.TypeFor[FuelInput]().FieldByName("Limit")
	if got := f.Tag.Get("maximum"); got != strconv.Itoa(siteFuelLimit) {
		t.Errorf("limit's maximum %q, want %d", got, siteFuelLimit)
	}
}

// TestTheAreaCeilingCountsEachKeysMinute: a key's areas are counted in the
// minute they fall in, one past the ceiling is refused with the wait to the
// next minute, another key has its own count, and a new minute starts over
// and drops the windows of minutes past.
func TestTheAreaCeilingCountsEachKeysMinute(t *testing.T) {
	c := newAreaCeiling(2)
	t0 := time.Date(2026, 12, 2, 10, 0, 15, 0, time.UTC)
	for i := range 2 {
		if _, ok := c.take("a", t0.Add(time.Duration(i)*time.Second)); !ok {
			t.Fatalf("area %d refused", i+1)
		}
	}
	if retry, ok := c.take("a", t0.Add(5*time.Second)); ok || retry != 40*time.Second {
		t.Errorf("third area: %v %v, want refused with 40s", ok, retry)
	}
	if _, ok := c.take("b", t0); !ok {
		t.Error("another key shares the count")
	}
	if _, ok := c.take("a", t0.Add(45*time.Second)); !ok {
		t.Error("the next minute is still refused")
	}
	if _, kept := c.win["b"]; kept || len(c.win) != 1 {
		t.Errorf("a past minute's windows are kept: %v", c.win)
	}
}
