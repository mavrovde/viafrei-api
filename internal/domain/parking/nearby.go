package parking

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// What is near a listed site, the OpenStreetMap car parks around a place,
// and the city's coach places and on-street bays: the platform's parking
// search's own blocks beside its list (its nearby rule, its OpenStreetMap car
// parks and its road context).

// OSMFamily is the family of OpenStreetMap's places, the nearby amenities and
// the car parks among them.
const OSMFamily = "osm"

const (
	// NearbyCityM is the radius around a city car park, a park and ride or
	// another site the platform reads amenities in.
	NearbyCityM = 500
	// NearbyMotorwayM is the radius around any other site, and around every
	// site along a motorway.
	NearbyMotorwayM = 300
	// NearbyPerSiteMax bounds the amenities named per site, one per amenity.
	NearbyPerSiteMax = 5
	// OSMOverfetch is how many more OpenStreetMap car parks are read than
	// listed, so the folded list still fills its limit.
	OSMOverfetch = 4
	// OSMTwinM: an OpenStreetMap car park this near a listed site is that
	// site.
	OSMTwinM = 75
	// OSMNamedTwinM: an OpenStreetMap car park this near a listed site of
	// the same name is that site.
	OSMNamedTwinM = 200
	// OSMSameSiteM: two OpenStreetMap car parks of one name this near are
	// one car park.
	OSMSameSiteM = 150
	// OSMSameStreetM: spaces along the kerb of streets of one name this near
	// are those of one street; farther off lies another town's.
	OSMSameStreetM = 1000
	// NearStreetM is how far from a place without a name the street that
	// says where it is may lie.
	NearStreetM = 100
	// SameStreetPointM: spaces along a kerb this near each other are said to be at
	// one street.
	SameStreetPointM = 30
)

// NearbyAmenities are the amenities read near a site, in the platform's
// words.
var NearbyAmenities = []string{"toilet", "shower", "restaurant", "snack", "cafe", "shop", "drinking_water"}

// cityKinds are the kinds under the city radius: the platform's car_park,
// park_and_ride and other.
var cityKinds = []Kind{KindGarage, KindParkAndRide, KindOther}

// NearbyRadiusM is the radius a site's amenities are read in.
func NearbyRadiusM(k Kind, alongRoad bool) int {
	if alongRoad || !slices.Contains(cityKinds, k) {
		return NearbyMotorwayM
	}
	return NearbyCityM
}

// NearbyRow is one amenity read near the site numbered Site (from 1, in the
// order the sites were asked): the nearest of its amenity.
type NearbyRow struct {
	Site        int
	Amenity     string
	Name        *string
	Metres      int
	At          geo.Point
	ExtractDate *string
	AmenityOf
}

// AmenityOf is what tells an amenity without a name from others: its own
// street, its operator and brand, and the facts of its kind.
type AmenityOf struct {
	Street, Operator, Brand *string
	More                    map[string]any
}

// Nearby is an amenity near a site.
type Nearby struct {
	Amenity     string
	Name        *string
	Metres      int
	At          geo.Point
	ExtractDate *string
	AmenityOf
	// NearStreet, for one without a name and a street, is the street nearest
	// it; nil when none is known.
	NearStreet *string
}

// NearbyOf are the amenities near the site numbered site: nearest first
// (then by amenity), one per amenity, none its own publisher states it has,
// at most NearbyPerSiteMax; the platform's nearbyOsmOf, which leaves out one
// without a name.
func NearbyOf(rows []NearbyRow, site int, stated Stated) []Nearby {
	mine := slices.DeleteFunc(slices.Clone(rows), func(r NearbyRow) bool { return r.Site != site })
	slices.SortStableFunc(mine, func(a, b NearbyRow) int {
		if a.Metres != b.Metres {
			return a.Metres - b.Metres
		}
		return strings.Compare(a.Amenity, b.Amenity)
	})
	out := []Nearby{}
	for _, r := range mine {
		if !slices.Contains(NearbyAmenities, r.Amenity) || slices.Contains(stated.Present, r.Amenity) ||
			slices.ContainsFunc(out, func(n Nearby) bool { return n.Amenity == r.Amenity }) {
			continue
		}
		name := r.Name
		if Unnamed(name) {
			name = nil
		} else if t := strings.TrimSpace(*name); t != *name {
			name = &t
		}
		out = append(out, Nearby{Amenity: r.Amenity, Name: name, Metres: r.Metres, At: r.At, ExtractDate: r.ExtractDate, AmenityOf: r.AmenityOf})
		if len(out) >= NearbyPerSiteMax {
			break
		}
	}
	return out
}

// OSMParkAndRidePattern keeps the OpenStreetMap car parks a park and ride
// question lists: those named P+R or park and ride.
const OSMParkAndRidePattern = `(\mp\s*[+&]\s*r\M)|(\mpark\s*(\+|&|and|und|n)\s*ride\M)`

// OSMQuery is whether q lists OpenStreetMap's car parks, and the pattern
// their name must match (nil: any name): a question at a place for any kind,
// a car park or a park and ride; never along a road, for a rest area or for a
// lorry.
func OSMQuery(q Query) (pattern *string, ok bool) {
	if q.Road != "" {
		return nil, false
	}
	switch q.Kind {
	case "", "car_park":
		return nil, true
	case "park_and_ride":
		p := OSMParkAndRidePattern
		return &p, true
	}
	return nil, false
}

// OSMCarPark is a car park OpenStreetMap maps.
type OSMCarPark struct {
	ID          string
	Name        *string
	Operator    *string
	Street      *string
	HouseNumber *string
	Postcode    *string
	Place       *string
	At          geo.Point
	ExtractDate *string
	DistanceM   float64
	// Rule is who may park there.
	Rule Rule
	// StreetSide is whether it is spaces along a street without a name of
	// their own; NearStreet, for a car park without a name, is its own street
	// or one of the nearest to it, nil when none is known.
	StreetSide bool
	NearStreet *string
	// Facts are what it states of itself.
	Facts placefacts.Facts
	// InRadius is how many car parks OpenStreetMap maps in the radius asked.
	InRadius int
}

// FoldOSM is the OpenStreetMap car parks of a list, from rows in its order:
// one per name within OSMSameSiteM by the name key, none that is a listed
// site (within OSMTwinM, or within OSMNamedTwinM under the same parking name),
// one per parking name within OSMSameSiteM. Car parks of two rules are never
// one, and one for a group only is a listed site by its name alone: a yard
// beside a public garage is not the garage.
func FoldOSM(rows []OSMCarPark, held []Site) []OSMCarPark {
	type keyed struct {
		row OSMCarPark
		key string
	}
	var named []keyed
	kept := siteGrid[keyed]{}
	for _, r := range rows {
		key := ""
		if r.Name != nil {
			key = nameKey(*r.Name)
		}
		if key == "" {
			named = append(named, keyed{row: r})
			continue
		}
		if !kept.any(r.At, func(k keyed) bool {
			return k.key == key && k.row.Rule.Same(r.Rule) && geo.MetresBetween(k.row.At, r.At) <= OSMSameSiteM
		}) {
			named = append(named, keyed{r, key})
			kept.add(r.At, keyed{r, key})
		}
	}
	out, listed := []OSMCarPark{}, siteGrid[OSMCarPark]{}
	for _, k := range named {
		r := k.row
		if slices.ContainsFunc(held, func(h Site) bool {
			d := metresBetween(h.Location, r.At)
			return (d <= OSMTwinM && r.Rule.forAll()) || (d <= OSMNamedTwinM && SameParkingName(h.Name, r.Name))
		}) {
			continue
		}
		if r.Name != nil {
			if listed.any(r.At, func(k OSMCarPark) bool { return SameSite(k.Name, k.At, k.Rule, r.Name, r.At, r.Rule) }) {
				continue
			}
			listed.add(r.At, r)
		}
		out = append(out, r)
	}
	return out
}

// siteGrid holds car parks by where they lie, so that one is compared with those
// within OSMSameSiteM alone and not with every other: a wide radius holds
// thousands.
type siteGrid[T any] map[[2]int][]T

// cell is the field of p, in Germany more than OSMSameSiteM wide and high.
func (g siteGrid[T]) cell(p geo.Point) [2]int {
	return [2]int{int(math.Floor(p.Lat / 0.002)), int(math.Floor(p.Lon / 0.004))}
}

func (g siteGrid[T]) add(p geo.Point, v T) { g[g.cell(p)] = append(g[g.cell(p)], v) }

// any is whether is holds for one of those near p.
func (g siteGrid[T]) any(p geo.Point, is func(T) bool) bool {
	c := g.cell(p)
	for lat := c[0] - 1; lat <= c[0]+1; lat++ {
		for lon := c[1] - 1; lon <= c[1]+1; lon++ {
			if slices.ContainsFunc(g[[2]int{lat, lon}], is) {
				return true
			}
		}
	}
	return false
}

// KerbKinds are how a car park is built (its fact "parking") that is spaces
// along a street.
var KerbKinds = []string{"street_side", "lane", "on_kerb", "half_on_kerb", "shoulder"}

// OfPlace is what a place states of itself, and who may park there; no rule for
// a place that is no car park.
type OfPlace struct {
	Facts placefacts.Facts
	Rule  *Rule
}

// Details are what a page of car parks is told further: what each states, by
// its key, and the street nearest each point asked (nil for none).
type Details struct {
	Stated  map[int64]OfPlace
	Streets []*string
}

// Unnamed is whether nothing names a place.
func Unnamed(name *string) bool { return name == nil || strings.TrimSpace(*name) == "" }

// StreetPoints are the points a list asks the streets of, for its car parks
// without a name and a street, in the list's order and at most so many: a
// look-up is most of what such a list costs. Spaces along a street within
// SameStreetPointM of others before them share their point. Which point a car
// park takes rests on nothing but those before it, so it is the same on every
// page of the list.
type StreetPoints struct {
	At    []geo.Point
	most  int
	kerbs []int // the numbers of the points of spaces along streets
}

// NewStreetPoints takes at most so many points.
func NewStreetPoints(most int) *StreetPoints { return &StreetPoints{most: most} }

// Of is the number of the point whose street says where the car park at p is;
// -1 beyond the bound, where nothing says it.
func (s *StreetPoints) Of(p geo.Point, streetSide bool) int {
	if streetSide {
		if i := slices.IndexFunc(s.kerbs, func(k int) bool { return metresBetween(p, s.At[k]) <= SameStreetPointM }); i >= 0 {
			return s.kerbs[i]
		}
	}
	if len(s.At) >= s.most {
		return -1
	}
	if streetSide {
		s.kerbs = append(s.kerbs, len(s.At))
	}
	s.At = append(s.At, p)
	return len(s.At) - 1
}

// OfStreets is the folded list with the street of each car park without a name,
// its own or the one look answers, as far as the page of limit from offset on
// needs it: the spaces along one street under one rule are one entry, the first
// of them, so those before the page's end are looked up, a page at a time until
// the page is full; of the others without a name those of the page alone.
//
// At most so many points of spaces along streets are looked up (StreetPoints);
// spaces beyond them say no street and are entries of their own. The pages of
// a list are the parts of one list, whatever their size. What follows the page
// is as it was read.
func OfStreets(folded []OSMCarPark, offset, limit, most int, look func([]geo.Point) ([]*string, error)) ([]OSMCarPark, error) {
	var (
		out     = []OSMCarPark{}
		asked   = NewStreetPoints(most) // of spaces along streets
		streets []*string
		need    = offset + limit
		kerbs   int
	)
	for len(folded) > 0 && len(out) < need {
		// The entries still missing, and of spaces along streets as many as
		// were looked up before, so that few steps do.
		n := min(need-len(out), limit, len(folded))
		for n < min(kerbs, len(folded)) && folded[n].StreetSide {
			n++
		}
		step := slices.Clone(folded[:n])
		folded = folded[n:]
		shared, own := map[int]int{}, []int{} // the point asked by the place's number; those of their own
		for i, r := range step {
			if !Unnamed(r.Name) {
				continue
			}
			step[i].NearStreet = r.Street
			switch {
			case r.Street != nil:
			case r.StreetSide:
				kerbs++
				if p := asked.Of(r.At, true); p >= 0 {
					shared[i] = p
				}
			case len(out)+i >= offset:
				own = append(own, i)
			}
		}
		at := slices.Clone(asked.At[len(streets):])
		for _, i := range own {
			at = append(at, step[i].At)
		}
		if len(at) > 0 {
			near, err := look(at)
			if err != nil {
				return nil, err
			}
			fresh := len(asked.At) - len(streets)
			streets = append(streets, near[:fresh]...)
			for n, i := range own {
				step[i].NearStreet = near[fresh+n]
			}
		}
		for i, r := range step {
			if p, ok := shared[i]; ok {
				r.NearStreet = streets[p]
			}
			if !slices.ContainsFunc(out, func(k OSMCarPark) bool {
				return k.StreetSide && r.StreetSide && SameKerb(k.NearStreet, k.At, k.Rule, r.NearStreet, r.At, r.Rule)
			}) {
				out = append(out, r)
			}
		}
	}
	return append(out, folded...), nil
}

// SameKerb is whether two groups of spaces along a street are those of one
// street under one rule.
func SameKerb(as *string, a geo.Point, ar Rule, bs *string, b geo.Point, br Rule) bool {
	return as != nil && bs != nil && ar.Same(br) && metresBetween(a, b) <= OSMSameStreetM && nameKey(*as) == nameKey(*bs)
}

// OSMPage is the page of OpenStreetMap's car parks an answer lists.
type OSMPage struct {
	// Offset is where the page begins in the folded list.
	Offset, Limit int
	HasMore       bool
	// Mapped is how many car parks OpenStreetMap maps in the radius, before
	// any are taken as one.
	Mapped int
}

// PageOSM cuts the page of limit car parks from offset on out of the folded
// list, of which read rows were read: it has more when the list goes on, or
// when the radius holds more than was read. An empty page has none: its cursor
// would be the one just asked with. So a page that is not full is the last one
// only when all of the radius was read (ReadOn).
func PageOSM(folded []OSMCarPark, read []OSMCarPark, offset, limit int) ([]OSMCarPark, OSMPage) {
	page := OSMPage{Offset: offset, Limit: limit}
	if len(read) > 0 {
		page.Mapped = read[0].InRadius
	}
	from := min(offset, len(folded))
	to := min(from+limit, len(folded))
	page.HasMore = to < len(folded) || (to > from && len(read) < page.Mapped)
	return folded[from:to], page
}

// ReadOn is how many rows to read for a page that ends at to when read of them
// left it short: twice as many, no more than the radius holds; 0 when the page is
// full, or all were read.
func ReadOn(folded, read []OSMCarPark, to int) int {
	if len(folded) >= to || len(read) == 0 || len(read) >= read[0].InRadius {
		return 0
	}
	return min(2*len(read), read[0].InRadius)
}

// OSMDataAsOf is the newest extract date of the car parks listed; nil when
// none is listed or none states one.
func OSMDataAsOf(rows []OSMCarPark) *string {
	var out *string
	for _, r := range rows {
		if r.ExtractDate != nil && (out == nil || *r.ExtractDate > *out) {
			out = r.ExtractDate
		}
	}
	return out
}

var notLetterOrDigit = regexp.MustCompile(`[^\p{L}\p{N}]+`)

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss")

// nameKey is a name as a comparison key, as the platform's nameKey.
func nameKey(name string) string {
	s := umlauts.Replace(strings.ToLower(strings.TrimSpace(name)))
	return strings.TrimSpace(notLetterOrDigit.ReplaceAllString(s, " "))
}

// metresBetween is the twin rule's own distance: a haversine on a sphere of
// 6 371 000 m, as the platform's osm-twins.
func metresBetween(a, b geo.Point) float64 {
	rad := math.Pi / 180
	dLat, dLon := (b.Lat-a.Lat)*rad, (b.Lon-a.Lon)*rad
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	h := math.Pow(math.Sin(dLat/2), 2) + float64(math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*math.Pow(math.Sin(dLon/2), 2))
	return 2 * 6_371_000 * math.Asin(math.Sqrt(h))
}

var (
	genericWords = setOf("parkhaus", "parkhaeuser", "parkplatz", "parkplaetze", "parkgarage", "tiefgarage", "garage", "hochgarage", "parkdeck", "parkpalette",
		"parken", "parking", "park", "ride", "pr", "p", "und", "am", "an", "der", "die", "das", "den", "dem", "zum", "zur", "im", "in", "bei", "beim",
		"the", "of", "car", "lot", "gmbh", "center", "centre", "zentrum", "bf", "bahnhof", "hbf", "station", "strasse", "str", "platz", "weg") //nolint:misspell // the platform's stop word, spelled as names spell it
	compassWords = setOf("nord", "sued", "ost", "west", "north", "south", "east", "mitte", "oben", "unten")
	roman        = regexp.MustCompile(`^(?:i|ii|iii|iv|v|vi|vii|viii|ix|x)$`)
	nameSuffix   = regexp.MustCompile(`(garage|platz|strasse|str)$`)
	parkAndRide  = regexp.MustCompile(`\bp\s*[+&]\s*r\b`)
	digit        = regexp.MustCompile(`\d`)
	leadingZeros = regexp.MustCompile(`(\D|^)0+(\d)`)
)

func setOf(words ...string) map[string]bool {
	out := make(map[string]bool, len(words))
	for _, w := range words {
		out[w] = true
	}
	return out
}

func foldWords(name string) []string {
	s := umlauts.Replace(strings.ToLower(name))
	s = parkAndRide.ReplaceAllString(s, " pr ")
	return strings.Fields(notLetterOrDigit.ReplaceAllString(s, " "))
}

func isMark(w string) bool { return digit.MatchString(w) || roman.MatchString(w) || compassWords[w] }

// nameWords are a parking name's own words: no generic or marking word, none
// shorter than three letters, a type suffix cut where four letters stay.
func nameWords(name string) map[string]bool {
	out := map[string]bool{}
	for _, w := range foldWords(name) {
		if genericWords[w] || isMark(w) || utf8.RuneCountInString(w) < 3 {
			continue
		}
		cut := nameSuffix.ReplaceAllString(w, "")
		if utf8.RuneCountInString(cut) >= 4 {
			out[cut] = true
		} else {
			out[w] = true
		}
	}
	return out
}

// nameMarks are a parking name's numbers, roman numerals and compass words.
func nameMarks(name string) map[string]bool {
	out := map[string]bool{}
	for _, w := range foldWords(name) {
		if isMark(w) {
			out[leadingZeros.ReplaceAllString(w, "${1}${2}")] = true
		}
	}
	return out
}

func subset(a, b map[string]bool) bool {
	for x := range a {
		if !b[x] {
			return false
		}
	}
	return true
}

// SameSite is whether two OpenStreetMap car parks are one, as the
// platform's foldOsmParking judges them: the same parking name within
// OSMSameSiteM by the twin rule's own distance, and one rule of who may park.
func SameSite(an *string, a geo.Point, ar Rule, bn *string, b geo.Point, br Rule) bool {
	// Names first: most car parks have none, and a list compares each with all.
	return an != nil && bn != nil && ar.Same(br) && metresBetween(a, b) <= OSMSameSiteM && SameParkingName(an, bn)
}

// SameParkingName is whether two names name one car park, as the platform's
// sameParkingName: the own words of one are among the other's, and their
// marks are the same.
func SameParkingName(a, b *string) bool {
	if a == nil || b == nil {
		return false
	}
	wa, wb := nameWords(*a), nameWords(*b)
	if len(wa) == 0 || len(wb) == 0 || (!subset(wa, wb) && !subset(wb, wa)) {
		return false
	}
	ma, mb := nameMarks(*a), nameMarks(*b)
	return len(ma) == len(mb) && subset(ma, mb)
}

// ContextRule is one kind of the road context a parking question at a place
// reads: the radius, how many are named, the variant named first, whether
// one is named per name, and whether a row's parts inside the radius are
// counted.
type ContextRule struct {
	Kind       string
	RadiusM    float64
	Limit      int
	Prefer     *string
	OnePerName bool
	CountParts bool
	Flag       *string
}

var preferParking = "parking"

// ContextRules are the platform's road context kinds of a parking question:
// the coach places within 2 km, the on-street bays within 300 m.
var ContextRules = []ContextRule{
	{Kind: "coach_parking", RadiusM: 2000, Limit: 3, Prefer: &preferParking},
	{Kind: "street_parking", RadiusM: 300, Limit: 3, CountParts: true},
}

// ContextOthersLimit is how many entries are named of each kind a source brings
// with it (AroundQuery.ContextOthers), as many as of the others.
const ContextOthersLimit = 3

// ContextAsked is whether q reads the road context: a question at a place
// for every kind, with no free-space or amenity filter.
func ContextAsked(q Query) bool {
	return q.Road == "" && q.Kind == "" && q.FreeMin == 0 && len(q.Amenities) == 0
}

// ContextRow is one road context row near the place: of its kind and family,
// with the publisher's facts; Total, Variants and Flagged count every row of
// its kind in the radius.
type ContextRow struct {
	Kind       string
	Family     string
	ID         string
	Variant    *string
	Name       *string
	Ref        *string
	Detail     *string
	Facts      map[string]any
	At         geo.Point
	DistanceM  float64
	LastSeenAt time.Time
	// ProviderUpdatedAt is the publisher's own date; nil when it states none.
	ProviderUpdatedAt *time.Time
	// ReadAt is when the source was last read with the entry in its list, also
	// when it answered that nothing had changed.
	ReadAt time.Time
	// KindName is what a source calls the kind, in KindLanguage; nil for a
	// kind the service has words of its own for.
	KindName, KindLanguage *string
	// DetailTranslation is Detail in the message language asked.
	DetailTranslation *translation.Result
	Total             int
	Variants          map[string]int
	PartsIn           int
	Flagged           *int
}

// HasOccupancyCaveat reports whether the family's publisher warns about its
// live figures: the warning (its register condition) is shown only with a
// figure of theirs.
func HasOccupancyCaveat(family string) bool { return answers.Of(family).LiveCaveat }

// Around is what a parking answer carries beside its list: per listed site
// the amenities near it, the OpenStreetMap car parks (nil when not asked)
// and the road context (nil when not asked).
type Around struct {
	Nearby      [][]Nearby
	OSMCarParks []OSMCarPark
	OSMPage     OSMPage
	OSMAsked    bool
	Context     []ContextRow
	ContextRead bool
	// ShareAlike are the share-alike databases' sites, read apart from the
	// list (Query.ShareAlikeApart): nil when not asked.
	ShareAlike []ShareAlikeBlock
	// Charging is, per listed site, the charging site nearest it (nil for
	// a site with none in reach); nil when not asked (Query.NearestCharging).
	Charging []*NearestCharging
	// Forecasts is, per listed site, its publisher's forecast (nil for a
	// site without one); nil when not asked (Query.Forecast).
	Forecasts []*Forecast
	// ForecastUnread is set when the forecast was asked and its read failed:
	// no site's is known, which is not that there is none.
	ForecastUnread bool
}

// ShareAlikeBlock is one share-alike family's sites near the position,
// nearest first, at most the limit, and whether the circle holds more.
type ShareAlikeBlock struct {
	Family  string
	Sites   []Site
	HasMore bool
}

// ShareAlikeBlocks groups the share-alike sites read (nearest first) by
// family, in the order each family's nearest site comes, each block cut to
// limit; empty, never nil, when none is read.
func ShareAlikeBlocks(sites []Site, limit int) []ShareAlikeBlock {
	out := []ShareAlikeBlock{}
	at := map[string]int{}
	for _, s := range sites {
		i, ok := at[s.Family]
		if !ok {
			i = len(out)
			at[s.Family] = i
			out = append(out, ShareAlikeBlock{Family: s.Family, Sites: []Site{}})
		}
		if len(out[i].Sites) == limit {
			out[i].HasMore = true
			continue
		}
		out[i].Sites = append(out[i].Sites, s)
	}
	return out
}

// AroundQuery is what the store reads beside a parking list: the amenities
// within Radii[i] of each Sites[i] and the car parks of OpenStreetMap, both
// of the families OSMFamilies (none read when empty); and the road context
// of the families ContextFamilies near At (not read when Context is unset).
type AroundQuery struct {
	At              geo.Point
	Now             time.Time
	Sites           []geo.Point
	Radii           []float64
	OSMFamilies     []string
	CarParks        bool
	CarParkRadiusM  float64
	Pattern         *string
	CarParkFetch    int
	Context         bool
	ContextFamilies []string
	// ContextOthers are the rules of the kinds the sources state themselves,
	// beside ContextRules.
	ContextOthers []ContextRule
	// ChargingSites are the sites whose nearest charging site of the
	// families ChargingFamilies within ChargingRadiusM is read (none read
	// when either is empty).
	ChargingSites    []geo.Point
	ChargingFamilies []string
	ChargingRadiusM  float64
}

// AroundRead is what an AroundQuery read.
type AroundRead struct {
	Nearby   []NearbyRow
	CarParks []OSMCarPark
	Context  []ContextRow
	Charging []ChargingRow
}
