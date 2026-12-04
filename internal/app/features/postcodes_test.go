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

// TestAPostcodeSearchReadsThePostcodesTheTextNames (#364): kind postcode
// reads the postcodes a typed text names from the places families the key
// may read, keeps a typed town only when it is the postcode's own, credits
// the addresses and, as a label, the gazetteer that named a town; a text
// that names no postcode reads nothing and credits none.
func TestAPostcodeSearchReadsThePostcodesTheTextNames(t *testing.T) {
	req.Covers(t, "FR-PLACE-001", "SEC-030")
	berlin, kassel := "Berlin", "Kassel"
	k := key("commercial", []access.Scope{"places"}, places.PostcodeFamily, places.KreisFamily)
	at := geo.Point{Lat: 52.53, Lon: 13.39}
	f := &fake{reg: postcodeRegister, pcMore: true, postcodes: []places.Postcode{
		{Code: "10115", Town: &berlin, Location: geo.Point{Lat: 52.53, Lon: 13.38}, Family: places.PostcodeFamily},
		{Code: "10117", Town: &kassel, TownFamily: places.KreisFamily, Location: at, Family: places.PostcodeFamily},
	}}
	a, err := service(f, nil).Places(context.Background(), k, places.Query{Text: " 101 ", Kind: places.KindPostcode, At: &at, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if q := f.gotPostcodeQ; q == nil || *q != (places.PostcodeQuery{Prefix: "101", Limit: 2}) ||
		!slices.Equal(slices.Sorted(slices.Values(f.gotPostcodeFams)), []string{places.KreisFamily, places.PostcodeFamily}) {
		t.Errorf("asked %+v of %v", f.gotPostcodeQ, f.gotPostcodeFams)
	}
	if len(a.Items) != 2 || !a.HasMore || a.Items[0].ID != "postcode:10115" || a.Items[0].Name != "Berlin" || *a.Items[0].Postcode != "10115" ||
		a.Items[0].Kind != places.KindPostcode || *a.Items[0].DistanceM != 676 || *a.Items[1].DistanceM != 0 {
		t.Errorf("items %+v (%d m)", a.Items, *a.Items[0].DistanceM)
	}
	if m := marked(a.Families); len(m) != 2 || m[places.PostcodeFamily][1] || !m[places.KreisFamily][1] {
		t.Errorf("credits %v", m)
	}
	// A town typed with a postcode keeps only the postcode it is the own of.
	a, err = service(f, nil).Places(context.Background(), k, places.Query{Text: "10117 Kassel-Wilhelmshöhe", Kind: places.KindPostcode, Limit: 5})
	if err != nil || len(a.Items) != 1 || a.Items[0].Name != "Kassel" || a.Items[0].DistanceM != nil {
		t.Errorf("a typed town: %+v, %v", a.Items, err)
	}
	// The addresses alone named the town: the gazetteer is not credited.
	f.postcodes = f.postcodes[:1]
	if a, err := service(f, nil).Places(context.Background(), k, places.Query{Text: "10115", Kind: places.KindPostcode, Limit: 5}); err != nil ||
		len(a.Families) != 1 || a.Families[0].Source.Family != places.PostcodeFamily {
		t.Errorf("the addresses' town: %+v, %v", a.Families, err)
	}
	// A text that names no postcode reads nothing and credits none.
	g := &fake{reg: postcodeRegister, postcodes: f.postcodes}
	if a, err := service(g, nil).Places(context.Background(), k, places.Query{Text: "Berlin", Kind: places.KindPostcode, Limit: 5}); err != nil ||
		len(a.Items) != 0 || len(a.Families) != 0 || g.gotPostcodeQ != nil {
		t.Errorf("no postcode: %+v, %v, asked %v", a, err, g.gotPostcodeQ)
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
		"post-check": {&fake{reg: postcodeRegister, postcodes: []places.Postcode{{Code: "10115", Family: "rd"}}}, full, features.ErrGateViolation},
		"provenance": {&fake{reg: postcodeRegister, postcodes: f.postcodes, provErr: errStore}, full, errStore},
	} {
		if _, err := service(c.f, nil).Places(context.Background(), c.k, places.Query{Text: "10115", Kind: places.KindPostcode, Limit: 5}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}
