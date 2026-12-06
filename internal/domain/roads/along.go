package roads

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// AlongPlacesMax is the most towns read along one motorway, as the
// platform's towns card reads them (CITIES_MAX; the A7, the longest, has
// fewer than half of this along it).
const AlongPlacesMax = 400

// TownClass is the class of a town by its population: a Großstadt ("big",
// from BigTownPopulation), a Mittelstadt ("mid", from MidTownPopulation),
// any other ("small").
func TownClass(population *int) string {
	return [...]string{"big", "mid", "small"}[townRank(population)]
}

// AlongPlace is a town along a motorway: the place, the junction it is
// along the road at (ExitCode, a location code, ExitM metres from its point;
// Exit and its place along the road once placed by AlongInRoadOrder), its
// official website (nil when none is held) and the motorways it is along,
// each at its nearest junction with that junction's lamp.
type AlongPlace struct {
	Place    places.Place
	ExitCode int
	ExitM    int
	Exit     Junction
	Website  *string
	Roads    []NeighbourRoad
}

// Neighbour is the place as a town with its motorways, whose Lamp is the
// worst of them.
func (a AlongPlace) Neighbour() Neighbour { return Neighbour{Place: a.Place, Roads: a.Roads} }

// AlongRead is the towns along a motorway and the lamp page of every
// junction their motorways are read at.
type AlongRead struct {
	Places []AlongPlace
	Pages  map[JunctionRef]Page
}

// AlongInRoadOrder is the towns of ps along the road whose register is r, as
// the platform's towns card lists them (citiesOf): each at its junction of
// the register, in the order of the road, then the larger first, then by
// key; a town whose junction the register does not hold is left out (its
// exit would lead nowhere). Each Exit is set from the register: its id, its
// number and name, its kilometre and its order.
func AlongInRoadOrder(r Register, ps []AlongPlace) []AlongPlace {
	at := make(map[int]int, len(r.Junctions))
	for i, j := range r.Junctions {
		if _, ok := at[j.Code]; !ok {
			at[j.Code] = i
		}
	}
	out := make([]AlongPlace, 0, len(ps))
	for _, p := range ps {
		i, ok := at[p.ExitCode]
		if !ok {
			continue
		}
		j := r.Junctions[i]
		order := i + 1
		p.Exit = Junction{ID: "58:1:" + strconv.Itoa(j.Code), Name: j.Name, Kind: "junction", Number: j.No, Lat: j.Lat, Lon: j.Lon, Km: j.Km, Order: &order}
		out = append(out, p)
	}
	pop := func(p AlongPlace) int {
		if p.Place.Population == nil {
			return 0
		}
		return *p.Place.Population
	}
	key := func(p AlongPlace) string {
		if p.Place.OfficialKey == nil {
			return ""
		}
		return *p.Place.OfficialKey
	}
	slices.SortStableFunc(out, func(a, b AlongPlace) int {
		return cmp.Or(cmp.Compare(*a.Exit.Order, *b.Exit.Order), cmp.Compare(pop(b), pop(a)), cmp.Compare(key(a), key(b)))
	})
	return out
}
