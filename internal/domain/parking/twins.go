package parking

import (
	"regexp"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// The platform's parking twin rule: one lot published by two sources is
// answered once. The platform's parking search and its pages run one rule
// (its source registry's "supersedes" edges, the provider-level edges, and
// the families that yield to any other row near them), so its site and its
// tool list the same lots; listParkingOptions folds by the same rule.

// twinRule is one edge: a row of Family (the broader table) within Within
// metres of a row of the edge's operator family is that operator's lot and is
// hidden behind it. SameExternalID asks the publisher's ids to agree too
// (a neighbour is never a twin), AnyKind lets the kinds differ, and
// SameNameWithin widens the radius for a pair whose names fold alike.
type twinRule struct {
	Family         string
	Within         float64
	SameExternalID bool
	AnyKind        bool
	SameNameWithin float64
}

// twinRules are the edges by the operator's family (the row kept): the
// registry's supersedes edges and the provider-level ones, as the platform
// states them.
var twinRules = map[string][]twinRule{
	// The registry's edges.
	"park_koeln_static":         {{Family: "park_nrw_parken", Within: 500, SameExternalID: true}},
	"park_christophorus_static": {{Family: "truckpark_static", Within: 300}},
	"park_bosch_static":         {{Family: "truckpark_static", Within: 300}},
	"park_thiersheim_static":    {{Family: "truckpark_static", Within: 300}},
	"hh_park_ride":              {{Family: "hh_parkhaeuser", Within: 50, AnyKind: true}},
	"muc_park_ride":             {{Family: "muc_parkhaeuser", Within: 100, AnyKind: true}},
	"kiel_park_ride":            {{Family: "kiel_parkplaetze", Within: 10, AnyKind: true}},
	// The provider-level edges.
	"truckpark_static":     {{Family: "autobahn", Within: 100, SameExternalID: true}},
	"park_nrw_parken":      {{Family: "park_wuppertal_static", Within: 500, SameExternalID: true}},
	"leipzig_pr":           {{Family: "park_leipzig_pr_static", Within: 60, SameNameWithin: 500}},
	"park_konstanz_static": {{Family: "parkapi_bw_konstanz", Within: 120, AnyKind: true}},
}

// parkAPIPrefix is the prefix of every family of MobiData BW's ParkAPI
// bundle, one per register id.
const parkAPIPrefix = "parkapi_bw_"

// yieldRadius is how near another family's row a row of this family yields to
// it (a bundle that republishes other publishers' sites); 0 for a family that
// does not yield.
func yieldRadius(family string) float64 {
	switch {
	case strings.HasPrefix(family, parkAPIPrefix):
		return 30
	case family == "vrr_park_ride":
		return 50
	}
	return 0
}

// parkAPIMaxAgeS is ParkAPI's declared maximum age of a reading that may
// be shown, in seconds: a registry fact of the source, not a tunable.
const parkAPIMaxAgeS = 1800

// maxReadingAge is a family's declared maximum age of a reading that may be
// shown; 0 when the family declares none.
func maxReadingAge(family string) time.Duration {
	if strings.HasPrefix(family, parkAPIPrefix) {
		return time.Duration(parkAPIMaxAgeS) * time.Second
	}
	return 0
}

// TwinRow is what the twin rule reads of a listed site.
type TwinRow struct {
	Family     string
	StoredKind string
	Name       *string
	At         geo.Point
	ExternalID *string
	Occupancy  *Occupancy
}

// siteID is one lorry site id however its publisher spelled it: a road in
// the id (DE-ST-A14_091) is folded onto the road's zero-padded number
// (DE-ST-014091), as the motorway operator's list spells the same site.
var siteID = regexp.MustCompile(`^(DE-[A-Z]{2})-A(\d{1,3})_(\d{3})$`)

func canonicalSiteID(id string) string {
	id = strings.TrimSpace(id)
	m := siteID.FindStringSubmatch(id)
	if m == nil {
		return id
	}
	return m[1] + "-" + strings.Repeat("0", 3-len(m[2])) + m[2] + m[3]
}

var (
	namePrefix = regexp.MustCompile(`^\s*(p\s*[+&]\s*r|parkplatz)\b`)
	nameRest   = regexp.MustCompile(`[^\p{L}\p{N}]+`)
)

// twinNameKey is a lot's name as two publishers may spell it: case,
// diacritics (ä to a, ß to ss), a leading P+R, P&R or Parkplatz,
// punctuation and spacing fold away; every word and number stays. Empty for
// a name that folds to nothing.
func twinNameKey(name *string) string {
	if name == nil {
		return ""
	}
	s := strings.ReplaceAll(strings.ToLower(*name), "ß", "ss")
	s, _, _ = transform.String(transform.Chain(norm.NFKD, runes.Remove(runes.In(unicode.M))), s)
	s = namePrefix.ReplaceAllString(s, " ")
	return strings.TrimSpace(nameRest.ReplaceAllString(s, " "))
}

// radiusOf is the radius a pair must lie within for rule r.
func (r twinRule) radiusOf(a, b TwinRow) float64 {
	if r.SameNameWithin == 0 {
		return r.Within
	}
	if k := twinNameKey(a.Name); k != "" && k == twinNameKey(b.Name) {
		return max(r.Within, r.SameNameWithin)
	}
	return r.Within
}

// matches reports whether row x is operator op's twin under r.
func (r twinRule) matches(op, x TwinRow) bool {
	if r.Family != x.Family || (!r.AnyKind && op.StoredKind != x.StoredKind) || metresBetween(op.At, x.At) > r.radiusOf(op, x) {
		return false
	}
	if !r.SameExternalID {
		return true
	}
	return x.ExternalID != nil && *x.ExternalID != "" && op.ExternalID != nil && *op.ExternalID != "" &&
		canonicalSiteID(*x.ExternalID) == canonicalSiteID(*op.ExternalID)
}

// hasShownReading reports whether the row carries a reading that will be
// shown: one within its family's declared maximum age.
func hasShownReading(r TwinRow, now time.Time) bool {
	if r.Occupancy == nil {
		return false
	}
	limit := maxReadingAge(r.Occupancy.Family)
	return limit == 0 || now.Sub(r.Occupancy.ObservedAt) <= limit
}

// hasFreshReading reports whether the row carries a reading a person may be
// shown as now: shown, and not stale.
func hasFreshReading(r TwinRow, now time.Time) bool {
	return hasShownReading(r, now) && !r.Occupancy.Stale
}

// FoldTwins folds rows by the platform's twin rule and answers, for each
// hidden row's index, the index of the row answered in its place: a row of
// a broader table near the operator's own row of the same lot is hidden
// behind it (the edges), and a row of a yielding family near any other family's
// row yields to it; between two yielding rows of different families, within
// the smaller radius, the row with a shown reading stays, else the first.
// Two rows of one yielding family are never compared.
func FoldTwins(rows []TwinRow, now time.Time) map[int]int {
	by := map[int]int{}
	for i, r := range rows {
		if o, ok := operatorOf(rows, r); ok {
			by[i] = o
			continue
		}
		if own := yieldRadius(r.Family); own > 0 {
			if o, ok := yieldedTo(rows, i, own, now); ok {
				by[i] = o
			}
		}
	}
	out := make(map[int]int, len(by))
	for i := range by {
		out[i] = finalStandIn(by, i)
	}
	return out
}

// operatorOf is the first row whose family has an edge that r is the twin of.
func operatorOf(rows []TwinRow, r TwinRow) (int, bool) {
	for j, op := range rows {
		for _, rule := range twinRules[op.Family] {
			if rule.matches(op, r) {
				return j, true
			}
		}
	}
	return 0, false
}

// yieldedTo is the row the yielding row i yields to: the first row of a
// family that does not yield within own metres, else the first better row of
// another yielding family within the smaller radius.
func yieldedTo(rows []TwinRow, i int, own float64, now time.Time) (int, bool) {
	r := rows[i]
	for j, x := range rows {
		if j != i && yieldRadius(x.Family) == 0 && metresBetween(x.At, r.At) <= own {
			return j, true
		}
	}
	live := hasShownReading(r, now)
	for j, x := range rows {
		theirs := yieldRadius(x.Family)
		if j == i || theirs == 0 || x.Family == r.Family || metresBetween(x.At, r.At) > min(own, theirs) {
			continue
		}
		if xLive := hasShownReading(x, now); xLive != live {
			if xLive {
				return j, true
			}
			continue
		}
		if j < i {
			return j, true
		}
	}
	return 0, false
}

// finalStandIn follows the stand-ins from i to the row nobody hides, or to
// a row already met (two rules of different kinds can meet head-on): that
// row then stays.
func finalStandIn(by map[int]int, i int) int {
	seen := map[int]bool{i: true}
	x := i
	for {
		next, ok := by[x]
		if !ok || seen[next] {
			return x
		}
		seen[next] = true
		x = next
	}
}

// ReadingChoice is whose reading a kept twin's line shows.
type ReadingChoice int

// The choices: its own; a hidden twin's (Lend, from that twin); none.
const (
	ReadingOwn ReadingChoice = iota
	ReadingLend
	ReadingWithhold
)

// ChooseReading is the failover between twins: the kept row's own reading
// while it is fresh; else the first hidden twin's fresh reading; when two or
// more of the lot's rows carry a reading and every one is stale, none; when
// only one row carries one, that row's, the twin's lent.
func ChooseReading(rows []TwinRow, kept int, standIn map[int]int, now time.Time) (ReadingChoice, int) {
	if hasFreshReading(rows[kept], now) {
		return ReadingOwn, kept
	}
	var twins []int
	for h := range rows {
		if s, ok := standIn[h]; ok && s == kept {
			twins = append(twins, h)
		}
	}
	if len(twins) == 0 {
		return ReadingOwn, kept
	}
	for _, h := range twins {
		if hasFreshReading(rows[h], now) {
			return ReadingLend, h
		}
	}
	var carriers []int
	for _, h := range append([]int{kept}, twins...) {
		if rows[h].Occupancy != nil {
			carriers = append(carriers, h)
		}
	}
	switch {
	case len(carriers) >= 2:
		return ReadingWithhold, kept
	case len(carriers) == 1 && carriers[0] != kept:
		return ReadingLend, carriers[0]
	}
	return ReadingOwn, kept
}

// FoldSites answers each lot once, as the platform's parking search does:
// the sites of no share-alike database folded by FoldTwins, each lot at the
// place of its first row in the list's order (the site standing for a
// hidden twin takes that twin's place when the twin comes first, so a lot
// read near the head of the list is never cut with its stand-in beyond the
// limit), each with the families of the twins it stands for (Also, credited
// beside it) and the twins' failover of the reading (ChooseReading). A
// share-alike site is never compared and stays where it is.
func FoldSites(sites []Site, now time.Time) []Site {
	row := make([]int, len(sites)) // the twin row of each site; -1 for a share-alike one
	var rows []TwinRow
	for i, s := range sites {
		row[i] = -1
		if !s.ShareAlike {
			row[i] = len(rows)
			rows = append(rows, TwinRow{Family: s.Family, StoredKind: s.StoredKind, Name: s.Name, At: s.Location, ExternalID: s.ExternalID, Occupancy: s.Occupancy})
		}
	}
	standIn := FoldTwins(rows, now)
	also := map[int][]string{}
	shown := map[int]bool{}
	for h := range rows {
		if k, ok := standIn[h]; ok {
			also[k] = append(also[k], rows[h].Family)
			shown[k] = true
		}
	}
	siteOf := make([]int, len(rows)) // the site of each twin row
	for i, k := range row {
		if k >= 0 {
			siteOf[k] = i
		}
	}
	placed := map[int]bool{}
	out := make([]Site, 0, len(sites))
	for i, s := range sites {
		k := row[i]
		if k < 0 {
			out = append(out, s)
			continue
		}
		// A row hidden behind a twin that is not itself shown in place
		// (a loop keeps both) gives its place to the row that stays.
		if to, hidden := standIn[k]; hidden && !shown[k] {
			k = to
		}
		if placed[k] {
			continue
		}
		placed[k] = true
		s = sites[siteOf[k]]
		s.Also = also[k]
		switch c, from := ChooseReading(rows, k, standIn, now); c {
		case ReadingLend:
			s.Occupancy = rows[from].Occupancy
		case ReadingWithhold:
			s.Occupancy = nil
		}
		out = append(out, s)
	}
	return out
}
