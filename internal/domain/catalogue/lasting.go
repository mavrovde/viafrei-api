package catalogue

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// RoadPoint is one named place of the location-code list on a federal or
// Land road: its code, the code of the next one along the road, the road's
// key, whether it is a junction (not a landmark), the group of its section,
// and the Gemeinde whose centre is nearest it. Motorways are the motorway
// junctions near it, nearest first, of a road's own read; Motorway, Parking
// and Charging say, in the list of roads' read, whether a motorway junction
// is near it, and else a family of a car park and of a charging site at it.
type RoadPoint struct {
	Code, Group         int
	Next                *int
	Key, Name           string
	Junction            bool
	AGS, Town, TownSlug *string
	Motorways           []RoadMotorway
	Motorway            bool
	Parking, Charging   *string
}

// land is the two-digit Land key of the point's Gemeinde, empty without one.
func (p RoadPoint) land() string {
	if p.AGS == nil || len(*p.AGS) < 2 {
		return ""
	}
	return (*p.AGS)[:2]
}

// RoadMotorway is a motorway junction near a road: the motorway, the
// junction's number (empty without one) and its name.
type RoadMotorway struct {
	Road string `json:"road"`
	No   string `json:"no"`
	Name string `json:"name"`
}

// Slug is the junction's exit page.
func (m RoadMotorway) Slug() string { return strings.ToLower(m.Road) + "/" + ExitSlug(m.No, m.Name) }

// RoadTown is a Gemeinde a road passes, by its page slug.
type RoadTown struct{ AGS, Name, Slug string }

// RoadsOf are the points of each road page, by its slug. A federal road is
// one page. The number of a Land's road stands for another road in each
// Land, so each section group of it is the road of the Land most of its
// points lie in (the lower key of two that hold as many); a group in no Land
// is no page's.
func RoadsOf(points []RoadPoint) map[string][]RoadPoint {
	type section struct {
		key   string
		group int
	}
	count := map[section]map[string]int{}
	for _, p := range points {
		if l := p.land(); l != "" {
			s := section{p.Key, p.Group}
			if count[s] == nil {
				count[s] = map[string]int{}
			}
			count[s][l]++
		}
	}
	out := map[string][]RoadPoint{}
	for _, p := range points {
		land, most := "", 0
		for l, n := range count[section{p.Key, p.Group}] {
			if n > most || (n == most && l < land) {
				land, most = l, n
			}
		}
		if slug, ok := RoadPageID(p.Key, land); ok {
			out[slug] = append(out[slug], p)
		}
	}
	return out
}

// Slug is the road's page slug: b51, or nw/l249 for a Land's road.
func (p RoadPage) Slug() string {
	slug, _ := RoadPageID(p.Key, p.Land)
	return slug
}

// RoadMessage are the stored messages of one source on a road, open or ended,
// of one type at one place: how many, when the first was first seen and the
// last last seen, the Gemeinde whose centre is nearest the place, and in a
// road's own read the place and the motorway junctions near it; none of these
// for messages that give no place.
type RoadMessage struct {
	Family, Key         string
	EventType           *string
	Total               int
	First, Last         time.Time
	AGS, Town, TownSlug *string
	Lat, Lon            *float64
	Motorways           []RoadMotorway
}

// Slug is the road page the messages are on, by their source's Land; false
// for a road without one.
func (m RoadMessage) Slug() (string, bool) {
	land, ok := RoadPageLand(m.Family)
	if !ok {
		return "", false
	}
	return RoadPageID(m.Key, land)
}

// LastingRule is when a road page holds something lasting by its course: at
// least Junctions named junctions in at least Towns Gemeinden, and something to
// use at it (a motorway junction within MotorwayM metres of a point of the
// road, or a car park or a charging site within NearM). Nearest is how many
// of each kind a road's facts list.
type LastingRule struct {
	Junctions, Towns int
	MotorwayM, NearM float64
	Nearest          int
}

// Holds reports whether the road of points holds something lasting, with
// the family of the car park or charging site that decides it; no family
// when a motorway junction does.
func (r LastingRule) Holds(points []RoadPoint) (family string, ok bool) {
	names, towns := map[string]bool{}, map[string]bool{}
	motorway, parking, charging := false, "", ""
	first := func(into *string, f *string) {
		if f != nil && (*into == "" || *f < *into) {
			*into = *f
		}
	}
	for _, p := range points {
		if p.Junction && p.Name != "" {
			names[p.Name] = true
		}
		if p.AGS != nil {
			towns[*p.AGS] = true
		}
		motorway = motorway || p.Motorway
		first(&parking, p.Parking)
		first(&charging, p.Charging)
	}
	if len(names) < r.Junctions || len(towns) < r.Towns {
		return "", false
	}
	if motorway {
		return "", true
	}
	family = cmp.Or(parking, charging)
	return family, family != ""
}

// LastingRoad is a road page that holds something lasting: its slug, the
// family that decided it (empty: the location-code list alone), and whether
// that is a source's messages rather than the road's course.
type LastingRoad struct {
	Slug, Family string
	Told         bool
}

// Credits are the families the road is listed by: the location-code list
// where its course decides, the gazetteer its towns are of, and the family
// that decided it.
func (r LastingRoad) Credits() []string {
	out := []string{GazetteerFamily}
	if !r.Told {
		out = append(out, ExitRegisterFamily)
	}
	if r.Family != "" {
		out = append(out, r.Family)
	}
	return out
}

// LastingRoads are the road pages that hold something lasting, by slug: those
// of points the rule holds for, and those a stored message was ever placed on,
// whose pages name the Gemeinden and sum up the messages.
func (r LastingRule) LastingRoads(points []RoadPoint, messages []RoadMessage) []LastingRoad {
	out := []LastingRoad{}
	course := map[string]bool{}
	for slug, ps := range RoadsOf(points) {
		if f, ok := r.Holds(ps); ok {
			out, course[slug] = append(out, LastingRoad{Slug: slug, Family: f}), true
		}
	}
	told := map[string]string{}
	for _, m := range messages {
		slug, ok := m.Slug()
		if !ok || m.AGS == nil || course[slug] {
			continue
		}
		if f, seen := told[slug]; !seen || m.Family < f {
			told[slug] = m.Family
		}
	}
	for slug, f := range told {
		out = append(out, LastingRoad{Slug: slug, Family: f, Told: true})
	}
	slices.SortFunc(out, func(a, b LastingRoad) int { return strings.Compare(a.Slug, b.Slug) })
	return out
}

// ErrNotComputed is the list of the lasting roads before its first read
// since the start ended: which roads are lasting is not known yet.
var ErrNotComputed = errors.New("catalogue: the lasting roads are not computed yet")

// GazetteerFamily is the family of the Gemeinden a road's towns are.
const GazetteerFamily = "bkg_gvisys"

// InRoadOrder are the points along the road: each section's chain from its
// first point to its last, by the list's own links, the sections in the
// list's order.
func InRoadOrder(points []RoadPoint) []RoadPoint {
	ps := slices.Clone(points)
	slices.SortFunc(ps, func(a, b RoadPoint) int { return cmp.Or(cmp.Compare(a.Group, b.Group), cmp.Compare(a.Code, b.Code)) })
	at, led := map[int]int{}, map[int]bool{}
	for i, p := range ps {
		at[p.Code] = i
	}
	for _, p := range ps {
		if p.Next != nil && *p.Next != p.Code {
			led[*p.Next] = true
		}
	}
	out, seen := make([]RoadPoint, 0, len(ps)), make([]bool, len(ps))
	follow := func(i int) {
		for !seen[i] {
			seen[i] = true
			out = append(out, ps[i])
			if ps[i].Next == nil {
				return
			}
			n, ok := at[*ps[i].Next]
			if !ok {
				return
			}
			i = n
		}
	}
	for i, p := range ps {
		if !led[p.Code] {
			follow(i)
		}
	}
	// A ring has no first point: it starts at its lowest code.
	for i := range ps {
		follow(i)
	}
	return out
}

// RoadObject is a filling station, charging site or car park at a road: how
// far it lies from the nearest point of the road, and its page's slug, nil
// for one without a page.
type RoadObject struct {
	ID, Family           string
	Name, Operator, Town *string
	Slug                 *string
	Lat, Lon, Metres     float64
}

// RoadObjects are how many objects of a kind lie at a road, the nearest of
// them, and the families of all of them.
type RoadObjects struct {
	Total    int
	Nearest  []RoadObject
	Families []string
}

// RoadFacts are the lasting facts of one road: the Länder and the Gemeinden
// it passes in road order, how many named junctions the location-code list
// gives it, the first and the last of them, the motorway junctions near it,
// what lies at it, and what the stored messages on it sum up to. The places of
// its messages are the road's too: their Gemeinden follow those of its points,
// by name.
type RoadFacts struct {
	Lands                   []string
	Towns                   []RoadTown
	Junctions               int
	From, To                string
	Motorways               []RoadMotorway
	Fuel, Charging, Parking RoadObjects
	Messages                []RoadMessage
}

// RoadFactsOf are the facts the points of one road and the stored messages on
// it give, without what lies at it.
func RoadFactsOf(points []RoadPoint, messages []RoadMessage) RoadFacts {
	f := RoadFacts{Lands: []string{}, Towns: []RoadTown{}, Motorways: []RoadMotorway{}, Messages: messages}
	names, seen := map[string]bool{}, map[string]bool{}
	along := InRoadOrder(points)
	placed := len(along)
	for _, m := range messages {
		along = append(along, RoadPoint{AGS: m.AGS, Town: m.Town, TownSlug: m.TownSlug, Motorways: m.Motorways})
	}
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	slices.SortStableFunc(along[placed:], func(a, b RoadPoint) int {
		return cmp.Or(strings.Compare(text(a.Town), text(b.Town)), strings.Compare(text(a.AGS), text(b.AGS)))
	})
	for _, p := range along {
		if p.Junction && p.Name != "" {
			if f.From == "" {
				f.From = p.Name
			}
			f.To = p.Name
			names[p.Name] = true
		}
		if l := p.land(); l != "" && !slices.Contains(f.Lands, l) {
			f.Lands = append(f.Lands, l)
		}
		if p.AGS != nil && p.Town != nil && !seen[*p.AGS] {
			seen[*p.AGS] = true
			t := RoadTown{AGS: *p.AGS, Name: *p.Town, Slug: Slugify(*p.Town)}
			if p.TownSlug != nil {
				t.Slug = *p.TownSlug
			}
			f.Towns = append(f.Towns, t)
		}
		for _, m := range p.Motorways {
			if !seen[m.Slug()] {
				seen[m.Slug()] = true
				f.Motorways = append(f.Motorways, m)
			}
		}
	}
	f.Junctions = len(names)
	return f
}
