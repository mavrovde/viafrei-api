package store

import (
	"strings"
	"testing"
)

// TestTheTripDelaysLandBoundRefusesARelationWithoutItsPlace: the bound goes
// where the relation filters the Trip Updates' source, exactly once; a
// relation without that place, or with it twice, panics instead of serving
// every Land's delays unbound.
func TestTheTripDelaysLandBoundRefusesARelationWithoutItsPlace(t *testing.T) {
	if got := tripDelaysOfLand(relTransitTripDelay); !strings.Contains(got, landOfDelay+" = left($1::text, 2) AND d.source = 'delfi_rt_tu'::text AND") {
		t.Fatalf("the bound is not in its place: %s", got)
	}
	const at = "WHERE d.source = 'delfi_rt_tu'::text AND"
	for name, rel := range map[string]string{
		"no place":   "select 1 from r d WHERE true",
		"two places": "select 1 " + at + " x " + at + " y",
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), "the Land bound has no place") {
					t.Fatalf("want the panic, got %v", r)
				}
			}()
			tripDelaysOfLand(rel)
		})
	}
}

// TestThePunctualityAreaBoundRefusesADefinitionWithoutItsPlace: the Länder of
// the punctuality definition are bound to the area's, and the area read reads
// that bound definition in place of the view, each exactly once; a definition
// or relation without that place, or with it twice, panics instead of
// counting every Land unbound.
func TestThePunctualityAreaBoundRefusesADefinitionWithoutItsPlace(t *testing.T) {
	if strings.Contains(punctualityOfArea, "VALUES ('01'::text)") || !strings.Contains(punctualityOfArea, `ARRAY["left"($1::text, 2)]`) {
		t.Fatalf("the Länder are not bound to the area: %s", punctualityOfArea)
	}
	if got := areaBound(relTransitPunctuality); strings.Contains(got, "FROM transit_punctuality_area_live p") || !strings.Contains(got, punctualityOfArea) {
		t.Fatalf("the area read still reads the view: %s", got)
	}
	const lands = "( VALUES ('01'::text), ('02'::text), ('03'::text), ('04'::text), ('05'::text), ('06'::text), ('07'::text), ('08'::text), ('09'::text), ('10'::text), ('11'::text), ('12'::text), ('13'::text), ('14'::text), ('15'::text), ('16'::text)) l(land)"
	const view = "FROM transit_punctuality_area_live p"
	for name, c := range map[string]struct {
		bind func(string) string
		def  string
		want string
	}{
		"no Länder":      {landsOfArea, "select 1", "the area bound has no place"},
		"Länder twice":   {landsOfArea, lands + lands, "the area bound has no place"},
		"no view":        {areaBound, "select 1", "the area bound has no place"},
		"the view twice": {areaBound, view + " " + view, "the area bound has no place"},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), c.want) {
					t.Fatalf("want the panic, got %v", r)
				}
			}()
			c.bind(c.def)
		})
	}
}

// TestTheKeptOfficialCellsNeverGrowWithoutEnd: 64 families sets are kept;
// the 65th drops them and is kept alone.
func TestTheKeptOfficialCellsNeverGrowWithoutEnd(t *testing.T) {
	var o officialCells
	for i := range 64 {
		o.keep(strings.Repeat("k", i+1), []string{"x"})
	}
	if len(o.kept) != 64 {
		t.Fatalf("kept %d sets, want 64", len(o.kept))
	}
	o.keep("last", []string{"y"})
	if len(o.kept) != 1 || o.kept["last"][0] != "y" {
		t.Fatalf("after the 65th: %v", o.kept)
	}
}

// TestThePreviousWindowRefusesADefinitionWithoutItsWindow: the trend's
// count shifts the punctuality definition's window once; a definition
// without it, or with it twice, panics instead of counting the live window
// as the earlier one.
func TestThePreviousWindowRefusesADefinitionWithoutItsWindow(t *testing.T) {
	if got := previousWindow(punctualityOfArea); !strings.Contains(got, "d0.observed_at < (now() - '00:30:00'::interval)") || strings.Contains(got, "d0.observed_at <= now()") {
		t.Fatalf("the window is not shifted: %s", got)
	}
	const w = "d0.observed_at >= (now() - '00:30:00'::interval) AND d0.observed_at <= now()"
	for name, def := range map[string]string{"no window": "select 1", "two windows": w + " " + w} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), "the previous window has no place") {
					t.Fatalf("want the panic, got %v", r)
				}
			}()
			previousWindow(def)
		})
	}
}

// TestTheKreisNarrowingRefusesADefinitionWithoutItsPlaces: the Kreis twin
// reads the Land's delays only for the trips with a delay in the Kreis, and
// the names of its key alone; a definition without its delays, its Land
// bound or its names once panics instead of reading the whole Land. A
// five-digit area reads the twins, any other the Land's statements.
func TestTheKreisNarrowingRefusesADefinitionWithoutItsPlaces(t *testing.T) {
	got := kreisOfArea(punctualityOfArea)
	for _, want := range []string{"AND d0.trip_id IN (SELECT d1.trip_id FROM ", ", 5) = $1::text AND d1.observed_at", "g.admin_code = $1::text || '000'", "g.admin_code = $1::text\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("the twin lacks %q", want)
		}
	}
	const (
		from = "FROM delays d0\n                          WHERE "
		end  = "\n                        ), tk AS ("
		land = "\"left\"(x, 2) = l.land AND d0.observed_at >= now()"
		city = "g.admin_code ~ '^[0-9]{5}000$'::text\n"
		kr   = "g.admin_code ~ '^[0-9]{5}$'::text\n"
	)
	for name, def := range map[string]string{
		"no delays":    "select 1",
		"no FROM":      "delays d0\n                          WHERE " + land + end,
		"delays twice": from + land + end + from + land + end,
		"no Land":      from + "true" + end,
		"no names":     from + land + end,
		"no districts": from + land + end + city,
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(r.(string), "the Kreis has no place") {
					t.Fatalf("want the panic, got %v", r)
				}
			}()
			kreisOfArea(def)
		})
	}
	if got := kreisOfArea(from + land + end + city + kr); !strings.Contains(got, "d1.observed_at >= now()") {
		t.Errorf("a definition with every place is not narrowed: %s", got)
	}
	for area, want := range map[string][2]stmt{
		"09162": {areaPunctualityOfKreis, areaPunctualityPreviousOfKreis},
		"09":    {areaPunctuality, areaPunctualityPrevious},
		"de":    {areaPunctuality, areaPunctualityPrevious},
	} {
		if punctualityOf(area, false).Name != want[0].Name || punctualityOf(area, true).Name != want[1].Name {
			t.Errorf("%s reads %s and %s", area, punctualityOf(area, false).Name, punctualityOf(area, true).Name)
		}
	}
}
