package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// postcodeRegister: the addresses' family and the gazetteer that names a
// postcode's town when no address does, both of the places domain.
var postcodeRegister = []access.Terms{
	{Family: places.PostcodeFamily, Domain: "places", UseClasses: all, Version: "v1"},
	{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"},
	{Family: "rd", Domain: "roads", UseClasses: all, Version: "v1"},
}

// TestAPostcodeSearchReadsTheOnePostcodeTheTextNames (#364): kind postcode
// reads the one whole postcode a typed text names from the places families
// the key may read, answers it as one row and never more to page, keeps a
// typed town only when it is the postcode's own, and credits the addresses
// on every row and the gazetteer, as a label, only on a row whose town it
// named; a text that names no whole postcode (a part of one among it) reads
// nothing, and an empty answer credits nothing (data-steward ruling
// 2026-12-04).
func TestAPostcodeSearchReadsTheOnePostcodeTheTextNames(t *testing.T) {
	req.Covers(t, "FR-PLACE-001", "SEC-030")
	berlin, kassel := "Berlin", "Kassel"
	k := key("commercial", []access.Scope{"places"}, places.PostcodeFamily, places.KreisFamily)
	at := geo.Point{Lat: 52.53, Lon: 13.39}
	ask := func(f *fake, text string) features.Answer[places.Place] {
		t.Helper()
		a, err := service(f, nil).Places(context.Background(), k, places.Query{Text: text, Kind: places.KindPostcode, At: &at, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	// A town the gazetteer named: one row, both credited, the gazetteer as a label.
	f := &fake{reg: postcodeRegister, postcode: &places.Postcode{Code: "10117", Town: &kassel, TownFamily: places.KreisFamily, Location: geo.Point{Lat: 52.53, Lon: 13.38}, Family: places.PostcodeFamily}}
	a := ask(f, "10117 Kassel-Wilhelmshöhe")
	if q := f.gotPostcodeQ; q == nil || *q != (places.PostcodeQuery{Code: "10117", Town: "Kassel-Wilhelmshöhe"}) ||
		!slices.Equal(slices.Sorted(slices.Values(f.gotPostcodeFams)), []string{places.KreisFamily, places.PostcodeFamily}) {
		t.Errorf("asked %+v of %v", f.gotPostcodeQ, f.gotPostcodeFams)
	}
	if len(a.Items) != 1 || a.HasMore || a.Items[0].ID != "postcode:10117" || a.Items[0].Name != "Kassel" || *a.Items[0].Postcode != "10117" ||
		a.Items[0].Kind != places.KindPostcode || *a.Items[0].DistanceM != 676 {
		t.Errorf("items %+v, more %v", a.Items, a.HasMore)
	}
	if m := marked(a.Families); len(m) != 2 || m[places.PostcodeFamily][1] || !m[places.KreisFamily][1] {
		t.Errorf("credits %v", m)
	}
	// The addresses named the town: the gazetteer is not credited.
	f.postcode = &places.Postcode{Code: "10115", Town: &berlin, Location: at, Family: places.PostcodeFamily}
	if a := ask(f, "10115"); len(a.Items) != 1 || len(a.Families) != 1 || a.Families[0].Source.Family != places.PostcodeFamily {
		t.Errorf("the addresses' town: %+v, %+v", a.Items, a.Families)
	}
	// Named by its code alone: the addresses are still credited.
	f.postcode = &places.Postcode{Code: "10119", Location: at, Family: places.PostcodeFamily}
	if a := ask(f, "10119"); len(a.Items) != 1 || a.Items[0].Name != "10119" || len(a.Families) != 1 || a.Families[0].Source.Family != places.PostcodeFamily {
		t.Errorf("by its code: %+v, %+v", a.Items, a.Families)
	}
	// Empty answers credit nothing: a town not the postcode's own, a
	// postcode no address carries, a text that names none or only a part of
	// one (which is not even read).
	f.postcode = &places.Postcode{Code: "10115", Town: &berlin, TownFamily: places.KreisFamily, Location: at, Family: places.PostcodeFamily}
	if a := ask(f, "10115 Köln"); len(a.Items) != 0 || len(a.Families) != 0 {
		t.Errorf("another town: %+v, %+v", a.Items, a.Families)
	}
	if a := ask(&fake{reg: postcodeRegister}, "10115"); len(a.Items) != 0 || len(a.Families) != 0 {
		t.Errorf("no address: %+v, %+v", a.Items, a.Families)
	}
	for _, text := range []string{"Berlin", "1011", "101"} {
		g := &fake{reg: postcodeRegister, postcode: f.postcode}
		if a := ask(g, text); len(a.Items) != 0 || len(a.Families) != 0 || g.gotPostcodeQ != nil {
			t.Errorf("%q: %+v, asked %v", text, a, g.gotPostcodeQ)
		}
	}
	full := k
	for name, c := range map[string]struct {
		f    *fake
		k    access.Record
		want error
	}{
		"register":   {&fake{reg: postcodeRegister, regErr: errStore}, full, errStore},
		"none":       {&fake{reg: postcodeRegister}, key("commercial", []access.Scope{"places"}, "rd"), access.ErrNonePermitted},
		"read":       {&fake{reg: postcodeRegister, pcErr: errStore}, full, errStore},
		"post-check": {&fake{reg: postcodeRegister, postcode: &places.Postcode{Code: "10115", Family: "rd"}}, full, features.ErrGateViolation},
		"provenance": {&fake{reg: postcodeRegister, postcode: f.postcode, provErr: errStore}, full, errStore},
	} {
		if _, err := service(c.f, nil).Places(context.Background(), c.k, places.Query{Text: "10115", Kind: places.KindPostcode, Limit: 1}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}
