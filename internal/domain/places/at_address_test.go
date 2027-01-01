package places

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

func s(v string) *string { return &v }

// door is an address row at (lat, lon).
func door(id, street, number string, postcode, place *string, lat, lon float64) Address {
	return Address{ID: id, Street: s(street), HouseNumber: s(number), Postcode: postcode, Place: place,
		Location: geo.Point{Lat: lat, Lon: lon}, OSMType: osm(id)}
}

func osm(id string) string {
	if id[0] == 'w' {
		return "way"
	}
	return "node"
}

// TestOneDoorMappedTwiceIsOneAddress (mcp #193 C1, C3, C5, C6): a node and
// a building's outline of one address 9 m apart are one address saying so;
// two points of one address further apart than SameDoorM stay two; two
// house numbers, or a row missing its number, never fold; the limit counts
// the folded addresses.
func TestOneDoorMappedTwiceIsOneAddress(t *testing.T) {
	rows := []Address{
		door("n1", "Unter den Linden", "1", nil, s("Berlin"), 52.51728, 13.39782),
		door("w1", "Unter den Linden", "1", s("10117"), s("Berlin"), 52.51720, 13.39782),
		door("n2", "Unter den Linden", "1", s("10117"), nil, 52.52000, 13.39782),
		door("n3", "Unter den Linden", "1a", s("10117"), s("Berlin"), 52.51728, 13.39782),
		{ID: "n4", Street: s("Unter den Linden"), Postcode: s("10117"), Location: geo.Point{Lat: 52.51728, Lon: 13.39782}},
		door("n5", "Unter den Linden", "1", s("10178"), s("Potsdam"), 52.51728, 13.39782),
	}
	got := FoldAddresses(rows, 10)
	if len(got) != 5 {
		t.Fatalf("%d addresses, want 5: %+v", len(got), got)
	}
	// The kept row carries postcode and town; the point shown is its own.
	if a := got[0]; a.ID != "w1" || len(a.Points) != 2 || a.SpreadM != 9 || a.Points[0].OSMType != "node" || a.Points[0].DistanceM != 9 || a.Points[1].DistanceM != 0 {
		t.Errorf("folded %+v", a)
	}
	// The far point says how far it lies from the first: 0.0028 degrees of
	// latitude, 311 m (C3).
	if got[0].FromFirstM != nil {
		t.Errorf("the first states %d m from itself", *got[0].FromFirstM)
	}
	if a := got[1]; a.ID != "n2" || len(a.Points) != 1 || a.SpreadM != 0 || a.FromFirstM == nil || *a.FromFirstM != 311 {
		t.Errorf("far point %+v", a)
	}
	if ids := []string{got[2].ID, got[3].ID, got[4].ID}; !slices.Equal(ids, []string{"n3", "n4", "n5"}) {
		t.Errorf("unfolded %v", ids)
	}
	if got := FoldAddresses(rows, 1); len(got) != 1 || len(got[0].Points) != 2 {
		t.Errorf("limit 1: %+v", got)
	}
	if got := FoldAddresses(nil, 3); got == nil || len(got) != 0 {
		t.Errorf("none: %#v", got)
	}
}

// TestWhatIsMappedAtAnAddress (mcp #193 C2, C4): the objects whose own
// tags carry the address, then those with no number within AtAddressM
// whose nearest address it is, one name's rows folded, the building that
// is the address first; none is an empty list.
func TestWhatIsMappedAtAnAddress(t *testing.T) {
	a := door("w1", "Unter den Linden", "1", s("10117"), s("Berlin"), 52.5172, 13.3978)
	cs := []AddressCandidate{
		{ID: "osm:node9", Name: new("Bertelsmann Stiftung"), Kind: "office=ngo", Street: s("Unter den Linden"), HouseNumber: s("1"), Postcode: s("10117"), DistanceM: 3, Family: "osm"},
		{ID: "osm:way7", Name: new("Kommandantenhaus"), Kind: "building=house", Street: s("Unter den Linden"), HouseNumber: s("1"), DistanceM: 5.4, Family: "osm"},
		{ID: "osm:node8", Name: new("kommandantenhaus"), Kind: "historic=building", Street: s("Unter den Linden"), HouseNumber: s(" 1 "), DistanceM: 6, Family: "osm"},
		// Another door, another postcode, too far, another street: none of them.
		{ID: "osm:node1", Name: new("Café"), Kind: "amenity=cafe", Street: s("Unter den Linden"), HouseNumber: s("2"), DistanceM: 1},
		{ID: "osm:node2", Name: new("Laden"), Kind: "shop=books", Street: s("Unter den Linden"), HouseNumber: s("1"), Postcode: s("10178"), DistanceM: 1},
		{ID: "osm:node3", Name: new("Weit"), Kind: "shop=books", Street: s("Unter den Linden"), HouseNumber: s("1"), DistanceM: 151},
		{ID: "osm:node4", Name: new("Ohne Straße"), Kind: "shop=books", HouseNumber: s("1"), DistanceM: 1},
		// No number of its own: at the address only as its nearest, near, on no other street.
		{ID: "osm:node5", Name: new("Kiosk"), Kind: "shop=kiosk", DistanceM: 12, NearestHere: true, Family: "osm"},
		{ID: "osm:node6", Name: new("Nachbar"), Kind: "shop=kiosk", DistanceM: 12},
		{ID: "osm:node7", Name: new("Fern"), Kind: "shop=kiosk", DistanceM: 31, NearestHere: true},
		{ID: "osm:node10", Name: new("Querstraße"), Kind: "shop=kiosk", Street: s("Behrenstraße"), DistanceM: 5, NearestHere: true},
		{ID: "osm:node11", Name: new("Ecke"), Kind: "shop=kiosk", Street: s("Unter den Linden"), HouseNumber: s(""), DistanceM: 5, NearestHere: true},
	}
	got := ObjectsAt(a, cs)
	var names []string
	for _, o := range got {
		names = append(names, *o.Name)
	}
	if !slices.Equal(names, []string{"Kommandantenhaus", "Bertelsmann Stiftung", "Ecke", "Kiosk"}) {
		t.Fatalf("objects %v", names)
	}
	if k := got[0]; !slices.Equal(k.Kinds, []string{"building=house", "historic=building"}) || !slices.Equal(k.AlsoNamed, []string{"kommandantenhaus"}) ||
		!k.OwnAddress || k.DistanceM != 5 {
		t.Errorf("folded %+v", k)
	}
	if k := got[3]; k.OwnAddress || k.DistanceM != 12 || len(k.AlsoNamed) != 0 {
		t.Errorf("loose %+v", k)
	}
	if got := ObjectsAt(a, nil); got == nil || len(got) != 0 {
		t.Errorf("none: %#v", got)
	}
	// One name met again with no new kind nor name keeps one entry.
	twice := ObjectsAt(a, []AddressCandidate{cs[1], cs[1]})
	if len(twice) != 1 || len(twice[0].Kinds) != 1 {
		t.Errorf("twice %+v", twice)
	}
	for kind, want := range map[string]bool{"building=yes": true, "historic=house": true, "natural=tree": true, "tourism=museum": true,
		"tourism=hotel": false, "amenity=townhall": true, "amenity=cafe": false, "office=ngo": false} {
		if holdsTheAddress(kind) != want {
			t.Errorf("%s holds the address: %v", kind, !want)
		}
	}
	if textOf(nil) != "" {
		t.Error("textOf(nil)")
	}
}

// What the rows folded into one name state: one rule where all its car parks
// have the same, else that they differ; the facts of the place before those of
// its car park, and none that two rows contradict.
func TestAnObjectTellsWhatItsRowsState(t *testing.T) {
	a := door("w1", "Ring", "1", nil, nil, 50, 9)
	row := func(key int64) AddressCandidate {
		return AddressCandidate{ID: "x", Name: new("Markt"), Kind: "k", Key: key, Street: s("Ring"), HouseNumber: s("1")}
	}
	customers, private := &parking.Rule{Who: []string{parking.WhoCustomers}}, &parking.Rule{Who: []string{parking.WhoPrivate}, Closed: true}
	open, shut := placefacts.Facts{Phone: s("+49 30 5550100")}, placefacts.Facts{Phone: s("+49 30 5550101")}
	stated := map[int64]parking.OfPlace{1: {Facts: open}, 2: {Facts: shut, Rule: customers}, 3: {Rule: customers}, 4: {Rule: private}, 5: {Facts: shut}}
	for name, c := range map[string]struct {
		keys    []int64
		rule    *parking.Rule
		several bool
		phone   *string
	}{
		"a shop":                     {[]int64{1}, nil, false, open.Phone},
		"a shop and its car park":    {[]int64{2, 1}, customers, false, open.Phone},
		"a car park":                 {[]int64{2, 3}, customers, false, shut.Phone},
		"car parks of several rules": {[]int64{2, 4, 3}, nil, true, shut.Phone},
		"two shops":                  {[]int64{1, 5}, nil, false, nil},
		"nothing read":               {[]int64{9}, nil, false, nil},
	} {
		var rows []AddressCandidate
		for _, k := range c.keys {
			rows = append(rows, row(k))
		}
		o := ObjectsAt(a, rows)[0]
		o.Tell(stated)
		if !slices.Equal(o.Keys, c.keys) || o.Rule != c.rule || o.HasSeveralRules != c.several || o.Facts.Phone != c.phone {
			t.Errorf("%s: %+v", name, o)
		}
	}
}

// TestAPlaceWithoutANameAtAnAddressStandsForItself: two places without a name
// are two objects, each told by its operator or brand and by the street of the
// address where it has none; rows of one name keep the operator they agree on.
func TestAPlaceWithoutANameAtAnAddressStandsForItself(t *testing.T) {
	a := door("w1", "Unter den Linden", "1", s("10117"), s("Berlin"), 52.5172, 13.3978)
	own := func(id string, name, operator, brand *string) AddressCandidate {
		return AddressCandidate{ID: id, Name: name, Operator: operator, Brand: brand, Kind: "amenity=atm", Street: s("Unter den Linden"), HouseNumber: s("1"), DistanceM: 3}
	}
	got := ObjectsAt(a, []AddressCandidate{
		own("osm:node1", nil, s("Bank"), nil), own("osm:node2", nil, nil, s("Bank")),
		{ID: "osm:node3", Kind: "amenity=toilets", DistanceM: 9, NearestHere: true},
		own("osm:node4", s("Post"), s("Post AG"), s("Post")), own("osm:node5", s("post"), s("Post AG"), nil),
	})
	if len(got) != 4 {
		t.Fatalf("%d objects: %+v", len(got), got)
	}
	if o := got[0]; o.Name != nil || o.Operator == nil || *o.Operator != "Bank" || o.Brand != nil || o.NearStreet != nil || len(o.AlsoNamed) != 0 {
		t.Errorf("by its operator %+v", o)
	}
	if o := got[1]; o.Name != nil || o.Operator != nil || o.Brand == nil || *o.Brand != "Bank" {
		t.Errorf("by its brand %+v", o)
	}
	if o := got[2]; *o.Name != "Post" || o.Operator == nil || *o.Operator != "Post AG" || o.Brand != nil || !slices.Equal(o.AlsoNamed, []string{"post"}) {
		t.Errorf("one name's rows %+v", o)
	}
	if o := got[3]; o.Name != nil || o.NearStreet == nil || *o.NearStreet != "Unter den Linden" {
		t.Errorf("by the street %+v", o)
	}
}
