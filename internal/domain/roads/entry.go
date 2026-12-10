package roads

import (
	"math"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// Town is the town a junction is near: the nearest municipality with a place
// page (10,000 people or more) within 10 km of it, as the platform's motorway
// register names a junction's town.
type Town struct {
	// ID is the place's id; AGS its eight-digit official key.
	ID, AGS, Name string
	// Slug is its place page's slug; nil when none is stored.
	Slug *string
}

// RegisterJunction is one named junction of a motorway's register: its
// location code, its number in the register (nil when it has none), its
// name, its type (AK, AD, AS; empty for another subtype), its point, its
// town (nil when none is near or none was read) and its kilometre along the
// road (junctionKm; nil when it lies on no chain of the line).
type RegisterJunction struct {
	Code     int
	No       *string
	Name     string
	Type     string
	Lat, Lon float64
	Town     *Town
	Km       *float64
	// Land is the two-digit key of the Land it lies in; nil when none was
	// read.
	Land *string
}

// RegisterPoint is one location-code point of the register's line, with the
// index of the junction it is (-1 when it is no named junction) and whether
// it is a Tank- und Rastanlage (type 3, subtype 3), named or not.
type RegisterPoint struct {
	Code     int
	Lat, Lon float64
	Junction int
	Service  bool
}

// Register is one motorway's junction register, as the platform places an
// entry on it: its named junctions in the order of the road, and its points
// chained in that order, each chain apart.
type Register struct {
	Junctions []RegisterJunction
	Line      [][]RegisterPoint
	// Services are the line's Tank- und Rastanlagen (location code type
	// P3.3) with a name, in line order.
	Services []ServicePoint
}

// ServicePoint is a Tank- und Rastanlage of the location code list (type
// 3, subtype 3) on a motorway's line: its code, its name and its point.
type ServicePoint struct {
	Code     int
	Name     string
	Lat, Lon float64
}

// RegisterOf is a motorway's register from its location-code points, built
// as the platform's motorway page builds it: the named junctions (type 1
// with a name) in the order of the road (RoadOrder, spurs beside the
// junction they branch from), and the line as its chains (orderedChains),
// each point with the index its junction has in that order. Towns are not
// read here.
func RegisterOf(points []LCLPoint) Register {
	index := map[int]int{}
	var out Register
	for _, p := range RoadOrder(points) {
		if p.Type != 1 || strings.TrimSpace(p.Name) == "" {
			continue
		}
		index[p.Code] = len(out.Junctions)
		out.Junctions = append(out.Junctions, RegisterJunction{Code: p.Code, No: p.No, Name: strings.TrimSpace(p.Name), Type: junctionType(p.Subtype), Lat: p.Lat, Lon: p.Lon})
	}
	chains := orderedChains(points)
	junctionKm(out.Junctions, index, chains)
	for _, ch := range chains {
		line := make([]RegisterPoint, len(ch))
		for i, p := range ch {
			j, ok := index[p.Code]
			if !ok {
				j = -1
			}
			line[i] = RegisterPoint{Code: p.Code, Lat: p.Lat, Lon: p.Lon, Junction: j, Service: p.Type == 3 && p.Subtype == 3}
			if p.Type == 3 && p.Subtype == 3 && p.Name != "" {
				out.Services = append(out.Services, ServicePoint{Code: p.Code, Name: p.Name, Lat: p.Lat, Lon: p.Lon})
			}
		}
		out.Line = append(out.Line, line)
	}
	return out
}

// junctionKm sets each junction's kilometre as the platform's motorway page
// measures it (junctionKm, its schematic kilometre): the distance walked
// along the chains in road order, each chain's own length counted and the
// gap between two chains not; a spur's junctions (spurIndexes) take the
// kilometre of the main point nearest the spur's first point (a spur is one
// beside a longer chain, so a main point is always there). One decimal.
func junctionKm(js []RegisterJunction, index map[int]int, chains [][]LCLPoint) {
	spurs := spurIndexes(chains)
	type mainPoint struct {
		p    LCLPoint
		road float64
	}
	var (
		onMain []mainPoint
		road   float64
	)
	set := func(p LCLPoint, km float64) {
		if j, ok := index[p.Code]; ok {
			v := math.Round(km*10) / 10
			js[j].Km = &v
		}
	}
	for c, ch := range chains {
		for k, p := range ch {
			if k > 0 {
				road += pointsApart(ch[k-1], p) / 1000
			}
			if spurs[c] {
				continue
			}
			onMain = append(onMain, mainPoint{p, road})
			set(p, road)
		}
	}
	for c, ch := range chains {
		if !spurs[c] {
			continue
		}
		best, bestM := onMain[0], math.Inf(1)
		for _, q := range onMain {
			if m := pointsApart(ch[0], q.p); m < bestM {
				best, bestM = q, m
			}
		}
		for _, p := range ch {
			set(p, best.road)
		}
	}
}

// junctionType is a junction's type by its subtype in the location code
// list: Kreuz, Dreieck, Anschlussstelle; empty for any other.
func junctionType(subtype int) string {
	switch subtype {
	case 1:
		return "AK"
	case 2:
		return "AD"
	case 3:
		return "AS"
	}
	return ""
}

// atJunctionM is how far from a junction a point is at it rather than
// between two; onLineM how far from the line a point may lie and still be
// placed on the motorway.
const (
	atJunctionM = 300.0
	onLineM     = 2000.0
)

type ll struct{ lat, lon float64 }

// entryMetres is the platform's flat distance of two points (the entry
// rules' own, not the great circle).
func entryMetres(a, b ll) float64 {
	kx := 111320 * math.Cos((a.lat+b.lat)/2*math.Pi/180)
	return math.Hypot((a.lon-b.lon)*kx, (a.lat-b.lat)*110574)
}

// onLine is a point projected on the register's line: the junction behind
// it and the one ahead in road order (-1 when none), or the junction it is
// at, and how far it lies off the line.
type onLine struct {
	lo, hi, at int
	offM       float64
}

// project projects p on the register's line, as the platform's entry rules
// do; false when the line is empty.
func (r Register) project(p ll) (onLine, bool) {
	type near struct {
		c, i    int
		t, offM float64
	}
	var best *near
	kx, ky := 111320*math.Cos(p.lat*math.Pi/180), 110574.0
	for c, ch := range r.Line {
		for i, a := range ch {
			t := 0.0
			q := ll{a.Lat, a.Lon}
			if i+1 < len(ch) {
				b := ch[i+1]
				dx, dy := (b.Lon-a.Lon)*kx, (b.Lat-a.Lat)*ky
				// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
				if l2 := float64(dx*dx) + float64(dy*dy); l2 != 0 {
					t = math.Max(0, math.Min(1, (float64((p.lon-a.Lon)*kx*dx)+float64((p.lat-a.Lat)*ky*dy))/l2))
				}
				q = ll{a.Lat + float64((b.Lat-a.Lat)*t), a.Lon + float64((b.Lon-a.Lon)*t)}
			} else if i > 0 {
				continue
			}
			if off := entryMetres(p, q); best == nil || off < best.offM {
				best = &near{c, i, t, off}
			}
		}
	}
	if best == nil {
		return onLine{}, false
	}
	ch := r.Line[best.c]
	for _, k := range []int{best.i, best.i + 1} {
		if k >= len(ch) || ch[k].Junction < 0 {
			continue
		}
		if x := ch[k]; entryMetres(p, ll{x.Lat, x.Lon}) <= atJunctionM+best.offM {
			return onLine{lo: x.Junction, hi: x.Junction, at: x.Junction, offM: best.offM}, true
		}
	}
	out := onLine{lo: -1, hi: -1, at: -1, offM: best.offM}
	start := best.i
	if best.t >= 1 {
		start = best.i + 1
	}
	for k := start; k >= 0; k-- {
		if ch[k].Junction >= 0 {
			out.lo = ch[k].Junction
			break
		}
	}
	start = best.i + 1
	if best.t <= 0 {
		start = best.i
	}
	for k := start; k < len(ch); k++ {
		if ch[k].Junction >= 0 {
			out.hi = ch[k].Junction
			break
		}
	}
	return out, true
}

var (
	foldMarks  = regexp.MustCompile(`[.\-–/()]+`)
	foldSpaces = regexp.MustCompile(`[` + jsSpace + `]+`)
	nameTypes  = regexp.MustCompile(`(?i)^(?:AS|AK|AD|Anschlussstelle|Autobahnkreuz|Autobahndreieck|Kreuz|Dreieck)[` + jsSpace + `]+`)
	nameNumber = regexp.MustCompile(`(?i)\([` + jsSpace + `]*\d+[a-z]?[` + jsSpace + `]*\)`)
	typedName  = regexp.MustCompile(`(?i)\b(kreuz|dreieck)\b`)
	erEnd      = regexp.MustCompile(`er\b`)
)

// fold is a name as the entry rules compare it: NFKC, lower case, ß as ss,
// dots, dashes, slashes and brackets as spaces, spaces single.
func fold(s string) string {
	s = strings.ReplaceAll(strings.ToLower(norm.NFKC.String(s)), "ß", "ss")
	return jsTrim(foldSpaces.ReplaceAllString(foldMarks.ReplaceAllString(s, " "), " "))
}

// foldName is a junction name folded without its type word and number.
func foldName(s string) string {
	return fold(nameNumber.ReplaceAllString(nameTypes.ReplaceAllString(s, ""), ""))
}

// replaceFirst is s with the first match of re replaced by nothing.
func replaceFirst(re *regexp.Regexp, s string) string {
	if m := re.FindStringIndex(s); m != nil {
		return s[:m[0]] + s[m[1]:]
	}
	return s
}

// junctionByName is the register's junction a name stands for ("AS
// Montabaur", "Offenbacher Kreuz"), matched whole after folding; -1 when
// none or several do.
func (r Register) junctionByName(name string) int {
	if jsTrim(name) == "" {
		return -1
	}
	f := foldName(name)
	if f == "" {
		return -1
	}
	bare := fold(nameNumber.ReplaceAllString(name, ""))
	hit, n := -1, 0
	for i, j := range r.Junctions {
		if g := foldName(j.Name); g == f || g == bare {
			hit, n = i, n+1
		}
	}
	if n == 1 {
		return hit
	}
	// "Offenbacher Kreuz" names an AK whose register name is "Offenbach":
	// the type word carries the class.
	if m := typedName.FindStringSubmatch(name); m != nil {
		base := fold(replaceFirst(erEnd, replaceFirst(typedName, name)))
		class := "AD"
		if strings.EqualFold(m[1], "kreuz") {
			class = "AK"
		}
		hit, n = -1, 0
		for i, j := range r.Junctions {
			if g := foldName(j.Name); j.Type == class && (g == base || strings.HasPrefix(g, base)) {
				hit, n = i, n+1
			}
		}
		if n == 1 {
			return hit
		}
	}
	return -1
}

// namedJunctions are the junctions a place name stands for: a junction
// whose own name or whose town is that name or starts with it as a whole
// word.
func (r Register) namedJunctions(name string) []int {
	f := fold(name)
	if f == "" {
		return nil
	}
	is := func(s string) bool {
		g := foldName(s)
		return g == f || strings.HasPrefix(g, f+" ")
	}
	var out []int
	for i, j := range r.Junctions {
		if is(j.Name) || (j.Town != nil && is(j.Town.Name)) {
			out = append(out, i)
		}
	}
	return out
}

// Placement is where a situation lies on its motorway's register: the
// junction pair it lies between, in the direction of travel where its
// direction is known (From == To when it lies at one junction), the town of
// the stretch, and the stretch in register order. The zero value (no From)
// is not placed. Land is the Land of the stretch (its town's junction's,
// else its second junction's). By and Point are set by PlacePlan only: who
// placed it (viafrei by its location codes or point, publisher by the ends
// its title names) and its map point (the stretch's middle, the junction,
// else the plan's own point; nil when none).
type Placement struct {
	From, To *RegisterJunction
	Town     *Town
	Land     *string
	By       string
	Point    *LatLon
	lo, hi   int
}

// Placed reports whether the situation lies on the register.
func (p Placement) Placed() bool { return p.From != nil }

// place is the placement on the register's junctions lo..hi.
func (r Register) place(lo, hi int) Placement {
	a, b := min(lo, hi), max(lo, hi)
	ja, jb := r.Junctions[a], r.Junctions[b]
	near := ja
	if ja.Town == nil {
		near = jb
	}
	land := near.Land
	if land == nil {
		land = jb.Land
	}
	return Placement{From: &ja, To: &jb, Town: near.Town, Land: land, lo: a, hi: b}
}

// placeOn places a situation with points (its own point) and its
// publisher's named ends, as the platform's entry rules do with no
// location code: the points projected on the line within onLineM, else the
// named ends matched against the register. Not placed otherwise.
func (r Register) placeOn(points []ll, ends []string) Placement {
	if len(r.Junctions) == 0 {
		return Placement{}
	}
	var js []int
	for _, p := range points {
		o, ok := r.project(p)
		if !ok || o.offM > onLineM {
			continue
		}
		if o.at >= 0 {
			js = append(js, o.at)
			continue
		}
		for _, x := range []int{o.lo, o.hi} {
			if x >= 0 {
				js = append(js, x)
			}
		}
	}
	if len(js) == 0 {
		for _, n := range ends {
			if j := r.junctionByName(n); j >= 0 {
				js = append(js, j)
			}
		}
	}
	if len(js) == 0 {
		return Placement{}
	}
	return r.place(slices.Min(js), slices.Max(js))
}

var sectionSplit = regexp.MustCompile(`^(.+?)[` + jsSpace + `]+-[` + jsSpace + `]+(.+)$`)

// sectionEnds are the two names of a publisher's stretch "X - Y", or the
// stretch itself when it is no pair.
func sectionEnds(section *string) []string {
	if section == nil {
		return nil
	}
	s := jsTrim(*section)
	if m := sectionSplit.FindStringSubmatch(s); m != nil {
		return []string{jsTrim(m[1]), jsTrim(m[2])}
	}
	return []string{s}
}

// operatorDirection is the road operator's subtitle as a direction text,
// "X → Y", as the platform reads it; empty when it is no "X -> Y" of at
// most 100 characters.
func operatorDirection(subtitle *string) string {
	if subtitle == nil {
		return ""
	}
	s := strings.TrimSpace(spaces.ReplaceAllString(*subtitle, " "))
	m := subtitleArrow.FindStringSubmatch(s)
	if m == nil || utf16Len(s) > 100 {
		return ""
	}
	return m[1] + " → " + m[2]
}

// travelSense is which way a direction text runs along the register (+1
// with its order, -1 against it, 0 when nothing says): its destination
// located on the register, on the side of the stretch most of its junctions
// lie on, else its origin on the side travel comes from, else the order of
// the publisher's two named ends.
func (r Register) travelSense(p Placement, text string, ends []string) int {
	t := strings.TrimSpace(spaces.ReplaceAllString(text, " "))
	arrow := towardArrow.FindStringSubmatch(t)
	toward, from := "", ""
	if arrow != nil {
		toward, from = arrow[2], arrow[1]
	} else if w := towardWord.FindStringSubmatch(t); w != nil {
		toward = w[1]
	}
	side := func(name string) int {
		after, before := 0, 0
		for _, k := range r.namedJunctions(strings.TrimSpace(name)) {
			if k > p.hi {
				after++
			} else if k < p.lo {
				before++
			}
		}
		switch {
		case after > before:
			return 1
		case before > after:
			return -1
		}
		return 0
	}
	if s := side(toward); s != 0 {
		return s
	}
	if s := side(from); s != 0 {
		return -s
	}
	if len(ends) == 2 {
		a, b := r.junctionByName(ends[0]), r.junctionByName(ends[1])
		if a >= 0 && b >= 0 && a != b {
			if b > a {
				return 1
			}
			return -1
		}
	}
	return 0
}

// PlaceSituation places a situation on its motorway's register as the
// platform's motorway page places an entry. The road operator's items
// (family operator) as its live entries: by their point, else the stretch
// their title names ("A3 | X - Y"), then, when the subtitle names a
// destination, turned into the direction of travel. Any other situation as
// a traffic message: by its point, in register order. Not placed when it
// lies on no junction of the register.
func PlaceSituation(r Register, s Situation, operator string) Placement {
	var points []ll
	if s.Location != nil {
		points = []ll{{s.Location.Lat, s.Location.Lon}}
	}
	if s.Family != operator {
		return r.placeOn(points, nil)
	}
	ends := sectionEnds(now.TitleSection(s.Road, s.Headline))
	p := r.placeOn(points, ends)
	if !p.Placed() || OperatorTowards(s.Subtitle) == nil || p.lo == p.hi {
		return p
	}
	if r.travelSense(p, operatorDirection(s.Subtitle), ends) == -1 {
		p.From, p.To = p.To, p.From
	}
	return p
}

// JunctionTownM is how far from a junction its town is looked for, and
// JunctionTownMinPopulation the people a town has at least: the platform's
// motorway register links a junction to the nearest Gemeinde with a place
// page within 10 km.
const (
	JunctionTownM             = 10_000
	JunctionTownMinPopulation = 10_000
)
