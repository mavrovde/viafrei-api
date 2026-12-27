package roads

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// The police and Land messages, the bridge states and the signed detours
// along a motorway, as the platform's motorway page reads them: every
// message source's events within MessagesCorridorM of the road's line, in
// force and of a source checked within its cadences, ranked; the
// motorway's own (its number named, or a bridge); the relay rule applied
// (a copy folded into the row that lists it, a national relay message
// left to the Land source answering there); the messages folded by site.

// MessagesCorridorM is how far from the line a message lies along the
// road, MessagesMax how many rows the read keeps (one more read says the
// list was cut): the page's.
const (
	MessagesCorridorM = 2_000
	MessagesMax       = 400
)

// TMCRegisterFamily is the location-code register a message placed by its
// codes is credited with.
const TMCRegisterFamily = answers.LocationCodeRegister

// MessageFamilies are the sources the messages read asks: the national
// messages, the Land messages and the city sources.
func MessageFamilies() []string { return answers.Current().Reading(answers.ReadMotorwayMessages) }

// PoliceSightFamilies are the sources the police sight is judged by: each
// Land's own police source and the national relay.
func PoliceSightFamilies() []string {
	return answers.Current().Which(func(f answers.Facts) bool { return f.Police != answers.PoliceNone })
}

// isBridges and isDetours say whether the source's rows are listed as bridge
// states, or as signed detours.
func isBridges(family string) bool { return answers.Of(family).Block == answers.BlockBridges }
func isDetours(family string) bool { return answers.Of(family).Block == answers.BlockDetours }

// BridgeFamilies are the sources of bridge states among the messages read.
func BridgeFamilies() []string {
	return slices.DeleteFunc(slices.Clone(MessageFamilies()), func(f string) bool { return !isBridges(f) })
}

// isLocalMessages reports whether the source is a Land's or a city's own of
// the messages read: its row of a message stands before a relay's.
func isLocalMessages(family string) bool {
	return answers.Of(family).Scope != answers.ScopeNational && slices.Contains(MessageFamilies(), family)
}

// isRelay reports whether the source is the national police relay itself.
func isRelay(family string) bool { return answers.Of(family).Police == answers.PoliceRelay }

// copyOf is the source this one repeats and how a copy is told; false for a
// source that repeats none.
func copyOf(family string) (answers.Copy, bool) {
	if c := answers.Of(family).Copies; len(c) > 0 {
		return c[0], true
	}
	return answers.Copy{}, false
}

var (
	// policeRelayLands are the Länder the national relay carries
	// (measured 2026-10-21: every one).
	policeRelayLands = []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12", "13", "14", "15", "16"}

	// relayOriginLands are the Länder a relayed message's id names.
	relayOriginLands = []struct {
		id   *regexp.Regexp
		land string
	}{
		{regexp.MustCompile(`_LMS-TH/58$`), "02"}, {regexp.MustCompile(`_LMS-HB/64$`), "04"}, {regexp.MustCompile(`_LMS-TH/65$`), "16"},
		{regexp.MustCompile(`_LMS-TH/66$`), "15"}, {regexp.MustCompile(`_LMS-TH/67$`), "13"}, {regexp.MustCompile(`_LMS-HE/54$`), "06"},
		{regexp.MustCompile(`_LMS-SN/59$`), "14"}, {regexp.MustCompile(`_LMS-BR/72$`), "11"}, {regexp.MustCompile(`_LMS-BR/61$`), "12"},
		{regexp.MustCompile(` NI LMS-NI *$`), "03"}, {regexp.MustCompile(` NW LMS-NW *$`), "05"}, {regexp.MustCompile(` SH LMS-SH *$`), "01"},
		{regexp.MustCompile(` BW LMS-BW *$`), "08"}, {regexp.MustCompile(` BY LMS-BY *$`), "09"}, {regexp.MustCompile(` SL LMS-SL *$`), "10"},
	}
)

// detourIDSuffix ends a detour's id: the closure's id with it.
const detourIDSuffix = "/umleitung"

// MessageRow is one event of the messages read: the reports' row with the
// publisher's own words for where and what, a signed detour's roads and
// vehicle scope, and the id of the origin a twin copies.
type MessageRow struct {
	now.ReportRow
	PlaceText, DetailText, DetourVia, TwinOf *string
	DetourVehicles                           *bool
	WordsPhase                               *WordsPhase
}

// RelayMuni is one municipality near a relayed message: its key and point.
type RelayMuni struct {
	AGS  string
	X, Y float64
}

// MessagesRead is what the store reads for the messages and bridges: the
// rows (one more than MessagesMax when the list was cut), the
// municipalities the relay rule asked for, the police sources' newest
// checks, the Länder of the road in its order and its junctions.
type MessagesRead struct {
	Rows   []MessageRow
	Munis  []RelayMuni
	Checks map[string]ampel.Confirmation
	Lands  []string
	Exits  []Junction
}

// SignedDetour is a detour a message signs: the roads it runs over and
// whether it is for some vehicles only.
type SignedDetour struct {
	Via          *string
	VehiclesOnly bool
}

// MessageEvent is one message as the motorway page reads it.
type MessageEvent struct {
	now.Event
	PlaceText, DetailText *string
	// DetailLines is DetailText as the publisher breaks its lines, which
	// tell its place from what happens there (NoteLines).
	DetailLines *string
	// WordsPhase is the phase of the works DetailText is of.
	WordsPhase            *WordsPhase
	Detour                *SignedDetour
	PublicationID, TwinOf *string
	Rank                  int
	Origins               []string
}

// cleanWords is a text with its white space single and trimmed, nil when
// nothing is left.
func cleanWords(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.Join(strings.FieldsFunc(*v, isJSSpace), " ")
	if t == "" {
		return nil
	}
	return &t
}

// MessageEventsOf are the rows as the page reads them: at most MessagesMax,
// ranked (the band, the longer delay, the newer start, the key), and
// whether the read held more.
func MessageEventsOf(rows []MessageRow) ([]MessageEvent, bool) {
	truncated := len(rows) > MessagesMax
	rows = rows[:min(len(rows), MessagesMax)]
	out := make([]MessageEvent, len(rows))
	for i, r := range rows {
		e := MessageEvent{Event: now.EventOf(r.ReportRow), PlaceText: cleanWords(r.PlaceText), DetailText: cleanWords(r.DetailText), DetailLines: r.DetailText, WordsPhase: r.WordsPhase, TwinOf: r.TwinOf}
		if r.EventType != nil && *r.EventType == "reroutingManagement" && r.DetourVehicles != nil {
			e.Detour = &SignedDetour{Via: cleanWords(r.DetourVia), VehiclesOnly: *r.DetourVehicles}
		}
		if r.Origin != "autobahn" {
			id := r.SourceKey
			e.PublicationID = &id
		}
		out[i] = e
	}
	slices.SortStableFunc(out, func(a, b MessageEvent) int { return now.CompareEvents(a.Event, b.Event) })
	for i := range out {
		out[i].Rank = i + 1
	}
	return out, truncated
}

func (e MessageEvent) publication() string {
	if e.PublicationID == nil {
		return ""
	}
	return *e.PublicationID
}

// namesMotorway says whether the message is the motorway's: its road is
// the motorway, or with no road its own words (where, else what) start
// with the motorway's number.
func namesMotorway(road string, e MessageEvent) bool {
	m := motorwayNumber.FindStringSubmatch(strings.TrimFunc(road, isJSSpace))
	if m == nil {
		return false
	}
	if e.Road != nil {
		return strings.ToUpper(strings.Join(strings.FieldsFunc(*e.Road, isJSSpace), "")) == "A"+m[1]
	}
	words := e.What
	if e.PlaceText != nil && strings.TrimFunc(*e.PlaceText, isJSSpace) != "" {
		words = *e.PlaceText
	}
	words = strings.TrimFunc(words, isJSSpace)
	head := motorwayHead.FindStringSubmatch(words)
	return head != nil && head[1] == m[1]
}

var (
	motorwayNumber = regexp.MustCompile(js(`(?i)^A\s?(\d{1,3})$`))
	// motorwayHead is a text's leading motorway number, its digits
	// whole: the number named followed by no digit (the platform's
	// (?!\d)) is all of them.
	motorwayHead = regexp.MustCompile(js(`^(?:BAB\s?|A\s?)(\d+)`))
)

// isNmsRelay says whether the source is the national relay or a failover.
func isNmsRelay(family string) bool {
	c, copies := copyOf(family)
	return isRelay(family) || copies && isRelay(c.Source)
}

// relayOriginOf is the family the publisher a relay names by the id of a
// message is credited as; empty when it names none.
func relayOriginOf(family, id string) string {
	for _, r := range answers.Of(family).Relayed {
		if r.Credit != "" && r.ID.MatchString(id) {
			return r.Credit
		}
	}
	return ""
}

// UnknownAuthor stands for the author of a relay's message whose id names none
// of the publishers the relay's facts list (answers.Facts.Relayed). It is no
// source, so it permits nothing, and it is never credited.
const UnknownAuthor = "?"

// RelayedFrom is the publisher a relay names as the author of its message by
// the message's id (id), as it is credited: UnknownAuthor where the relay's
// facts list publishers and the id is none's; none when the facts ask no other
// credit for it, when the relay's licence covers whatever it passes on
// (answers.Facts.LicenceCoversRelayed), and for a source that relays nothing.
func RelayedFrom(family, id string) []string {
	if o := relayOriginOf(family, id); o != "" {
		return []string{o}
	}
	f := answers.Of(family)
	if len(f.Relayed) == 0 || f.LicenceCoversRelayed || slices.ContainsFunc(f.Relayed, func(r answers.Relayed) bool { return r.ID.MatchString(id) }) {
		return nil
	}
	return []string{UnknownAuthor}
}

func relayOriginLandOf(family, id string) string {
	if !isNmsRelay(family) {
		return ""
	}
	for _, r := range answers.Of(family).Relayed {
		if r.Land != nil && r.ID.MatchString(id) {
			return *r.Land
		}
	}
	for _, r := range relayOriginLands {
		if r.id.MatchString(id) {
			return r.land
		}
	}
	return ""
}

// told reports whether a copy of family's is told by by.
func told(family, by string) bool {
	c, ok := copyOf(family)
	return ok && c.By == by
}

func detourClosureID(family string, id *string) *string {
	if !told(family, answers.ByPlace) || id == nil || !strings.HasSuffix(*id, detourIDSuffix) {
		return nil
	}
	c := strings.TrimSuffix(*id, detourIDSuffix)
	return &c
}

func relayKeysOf(family string, id, twinOf *string) []string {
	if told(family, answers.ByPlace) {
		if twinOf == nil {
			return nil
		}
		return []string{*twinOf}
	}
	var out []string
	if id != nil {
		out = append(out, *id)
	}
	if told(family, answers.ByNode) && twinOf != nil && (id == nil || *twinOf != *id) {
		out = append(out, *twinOf)
	}
	return out
}

// nearestMuniAGS is the key of the municipality nearest the point, on a
// tie the smaller key; "" when none.
func nearestMuniAGS(munis []RelayMuni, lat, lon float64) string {
	best, bestD := "", 0.0
	k := math.Cos(lat * math.Pi / 180)
	for _, m := range munis {
		dx, dy := (m.X-lon)*k, m.Y-lat
		// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
		d := float64(dx*dx) + float64(dy*dy)
		if best == "" || d < bestD || (d == bestD && m.AGS < best) {
			best, bestD = m.AGS, d
		}
	}
	return best
}

// answeringLands are the Länder whose own message source answers among
// the events, sorted.
func answeringLands(events []MessageEvent) []string {
	var lands []string
	for _, e := range events {
		if f := answers.Of(e.Source); f.Scope == answers.ScopeLand && f.Land != "" && !slices.Contains(lands, f.Land) {
			lands = append(lands, f.Land)
		}
	}
	slices.Sort(lands)
	return lands
}

// RelayMuniAsk is what the relay rule needs to know of the national relay's
// messages: the points of its messages that are no jam (longitudes,
// latitudes); false when it needs nothing (no Land source answers, or
// every relayed message names its Land).
func RelayMuniAsk(events []MessageEvent) (lons, lats []float64, ok bool) {
	if len(answeringLands(events)) == 0 || !slices.ContainsFunc(events, func(e MessageEvent) bool {
		return isNmsRelay(e.Source) && e.Kind != "jam" && relayOriginLandOf(e.Source, e.publication()) == ""
	}) {
		return nil, nil, false
	}
	lons, lats = []float64{}, []float64{}
	for _, e := range events {
		if isRelay(e.Source) && e.Kind != "jam" && e.Lat != nil && e.Lon != nil {
			lons, lats = append(lons, *e.Lon), append(lats, *e.Lat)
		}
	}
	return lons, lats, true
}

// carriedBy are the sources and origins folded into one row.
type carriedBy struct{ families, origins []string }

func (c *carriedBy) add(family, origin string) {
	if !slices.Contains(c.families, family) {
		c.families = append(c.families, family)
	}
	if origin != "" && !slices.Contains(c.origins, origin) {
		c.origins = append(c.origins, origin)
	}
}

// applyRelayRule is the platform's relay rule over the events in their
// order: a copy folded into its origin's row, a national relay message
// folded into the Land or city row listing it, or left to the Land source
// answering where it lies (counted, not shown); a detour a twin source
// signs beside its closure is not a row (the page lists none of them). The
// rows shown in their order, and how many were left to a Land.
func applyRelayRule(events []MessageEvent, munis []RelayMuni) ([]MessageEvent, int) {
	lands := answeringLands(events)
	listers := map[string]int{}
	for i, e := range events {
		if _, seen := listers[e.publication()]; e.PublicationID != nil && !seen && isLocalMessages(e.Source) {
			listers[*e.PublicationID] = i
		}
	}
	originRow := map[string]int{}
	origins := map[string]bool{}
	for _, e := range events {
		if c, ok := copyOf(e.Source); ok {
			origins[c.Source] = true
		}
	}
	for i, e := range events {
		if k := e.Source + "#" + e.publication(); origins[e.Source] && e.Kind != "jam" && e.PublicationID != nil {
			if _, seen := originRow[k]; !seen {
				originRow[k] = i
			}
		}
	}
	originOf := func(relayOf string, keys []string) (int, bool) {
		for _, k := range keys {
			if i, ok := originRow[relayOf+"#"+k]; ok {
				return i, true
			}
		}
		return 0, false
	}
	for _, e := range events {
		origin, ok := copyOf(e.Source)
		if !ok || e.PublicationID == nil {
			continue
		}
		if o, found := originOf(origin.Source, relayKeysOf(e.Source, e.PublicationID, e.TwinOf)); found {
			if l, listed := listers[*e.PublicationID]; listed && events[l].Source == e.Source {
				listers[*e.PublicationID] = o
			}
		}
	}
	carried := map[string]*carriedBy{}
	carry := func(key string) *carriedBy {
		if carried[key] == nil {
			carried[key] = &carriedBy{}
		}
		return carried[key]
	}
	var (
		out        []MessageEvent
		toldByLand int
	)
	for _, e := range events {
		if e.Detour != nil && detourClosureID(e.Source, e.PublicationID) != nil {
			continue
		}
		relayOf, relaying := copyOf(e.Source)
		var keys []string
		if relaying && e.Kind != "jam" {
			keys = relayKeysOf(e.Source, e.PublicationID, e.TwinOf)
		}
		if o, found := originOf(relayOf.Source, keys); found {
			carry(events[o].Key).add(e.Source, "")
			continue
		}
		own := ""
		if isNmsRelay(e.Source) && e.PublicationID != nil {
			own = relayOriginOf(e.Source, *e.PublicationID)
		}
		if isNmsRelay(e.Source) {
			id := e.publication()
			if l, listed := listers[id]; listed {
				carry(events[l].Key).add(e.Source, own)
				continue
			}
			if len(lands) > 0 && e.Kind != "jam" {
				land := relayOriginLandOf(e.Source, id)
				if land == "" && e.Lat != nil && e.Lon != nil {
					if ags := nearestMuniAGS(munis, *e.Lat, *e.Lon); ags != "" {
						land = ags[:2]
					}
				}
				if land == "" || slices.Contains(lands, land) {
					toldByLand++
					continue
				}
			}
		}
		if isNmsRelay(e.Source) {
			e.Origins = RelayedFrom(e.Source, e.publication())
		}
		out = append(out, e)
	}
	for i, e := range out {
		c := carried[e.Key]
		if c == nil {
			continue
		}
		also := slices.DeleteFunc(append(slices.Clone(e.Also), c.families...), func(s string) bool { return s == e.Source })
		slices.Sort(also)
		out[i].Also = slices.Compact(also)
		if os := append(slices.Clone(e.Origins), c.origins...); len(os) > 0 {
			slices.Sort(os)
			out[i].Origins = slices.Compact(os)
		}
	}
	return out, toldByLand
}

// The site fold: messages of works, a closure or a restriction with the
// same words, near each other, are one site told several times.
const (
	roadSiteFoldM   = 3_000
	streetSiteFoldM = 250
)

var (
	siteSeverity = map[string]int{"closure": 0, "roadworks": 1, "restriction": 2}
	siteMarks    = regexp.MustCompile(`[\x{0300}-\x{036f}]`)
	siteFiller   = regexp.MustCompile(`\b(richtung|in|beiden|richtungen|aus|nach|von|zwischen|und|der|die|das|a\d+)\b`)
	siteSplit    = regexp.MustCompile(`[^a-z0-9ß]+`)
	subtitleWay  = regexp.MustCompile(js(`^(.+?)\s*-+>\s*(.+)$`))
	stretchOpen  = regexp.MustCompile(js(`(?i)(?:zwischen|zw\.)\s`))
	stretchAnd   = regexp.MustCompile(js(`\s(?:und|u\.)\s`))
)

// siteWords are a text's words without accents and filler, sorted.
func siteWords(text *string) string {
	if text == nil {
		return ""
	}
	t := siteMarks.ReplaceAllString(norm.NFKD.String(strings.ToLower(*text)), "")
	t = siteFiller.ReplaceAllString(t, " ")
	var words []string
	for _, w := range siteSplit.Split(t, -1) {
		if utf8.RuneCountInString(w) > 1 {
			words = append(words, w)
		}
	}
	slices.Sort(words)
	return strings.Join(words, " ")
}

// roadSiteKey is the site a message of works, a closure or a restriction
// is: its road and its words (its place's when it has no road); nil for
// any other or with no words.
func roadSiteKey(e MessageEvent) *string {
	if _, ok := siteSeverity[e.Kind]; !ok {
		return nil
	}
	text := &e.What
	if e.Road == nil {
		text = e.PlaceText
	}
	words := siteWords(text)
	if words == "" {
		return nil
	}
	road := ""
	if e.Road != nil {
		road = *e.Road
	}
	k := "works|" + road + "|" + words
	return &k
}

// subtitleDirection is the carriageway a subtitle states, from → to; ""
// when none (or a subtitle over a hundred characters).
func subtitleDirection(subtitle *string) string {
	if subtitle == nil {
		return ""
	}
	s := strings.Join(strings.FieldsFunc(*subtitle, isJSSpace), " ")
	m := subtitleWay.FindStringSubmatch(s)
	if m == nil || utf16Len(s) > 100 {
		return ""
	}
	return m[1] + " → " + m[2]
}

// endsSwapped says whether two texts are one message told once a
// direction: equal but for the two ends of the stretch they name
// ("zwischen X und Y" against "zwischen Y und X").
func endsSwapped(a, b string) bool {
	x := strings.Join(strings.FieldsFunc(a, isJSSpace), " ")
	y := strings.Join(strings.FieldsFunc(b, isJSSpace), " ")
	if x == y || len(x) != len(y) {
		return false
	}
	for _, open := range stretchOpen.FindAllStringIndex(x, -1) {
		if r, _ := utf8.DecodeLastRuneInString(x[:open[0]]); open[0] > 0 && (unicode.IsLetter(r) || unicode.IsNumber(r)) {
			continue
		}
		at := open[1]
		if y[:at] != x[:at] {
			continue
		}
		restX, restY := x[at:], y[at:]
		for _, and := range stretchAnd.FindAllStringIndex(restX, -1) {
			// The first end is never blank: the texts' white space is
			// single, so the stretch's words follow its opening at once.
			first, after := restX[:and[0]], restX[and[1]:]
			for k := range after {
				second := after[:k+utf8RuneLen(after[k:])]
				if !strings.HasPrefix(restY, second) {
					break
				}
				if restY == second+restX[and[0]:and[1]]+first+after[len(second):] {
					return true
				}
			}
		}
	}
	return false
}

// utf8RuneLen is the length of the first character of s.
func utf8RuneLen(s string) int {
	_, n := utf8.DecodeRuneInString(s)
	return n
}

// near says whether two messages lie within the fold's reach: 3 km on a
// road, 250 m on a street.
func near(a, b MessageEvent) bool {
	if a.Lat == nil || a.Lon == nil || b.Lat == nil || b.Lon == nil {
		return false
	}
	reach := float64(roadSiteFoldM)
	if a.Road == nil {
		reach = streetSiteFoldM
	}
	return geo.MetresBetween(geo.Point{Lat: *a.Lat, Lon: *a.Lon}, geo.Point{Lat: *b.Lat, Lon: *b.Lon}) <= reach
}

func sameTime(a, b *time.Time) bool {
	return (a == nil) == (b == nil) && (a == nil || a.Equal(*b))
}

// swappedPair says whether two of the messages are one told once a
// direction.
func swappedPair(events []MessageEvent) bool {
	words := func(e MessageEvent) string {
		switch {
		case e.DetailText != nil:
			return *e.DetailText
		case e.PlaceText != nil:
			return *e.PlaceText
		}
		return e.What
	}
	for i, a := range events {
		for _, b := range events[i+1:] {
			if a.Source == b.Source && a.Kind == b.Kind && sameTime(a.Since, b.Since) && sameTime(a.Until, b.Until) && endsSwapped(words(a), words(b)) {
				return true
			}
		}
	}
	return false
}

// roadSite is one site: the message shown, its members, and whether they
// tell both directions.
type roadSite struct {
	key            *string
	first, shown   MessageEvent
	members        []MessageEvent
	bothDirections bool
}

// foldRoadSites folds the messages, in their order, into sites: one of
// the same key near the site's first message joins it. The message shown
// is the first, or the severest member when that is of another kind.
func foldRoadSites(events []MessageEvent) []roadSite {
	var sites []*roadSite
	for _, e := range events {
		key := roadSiteKey(e)
		i := -1
		if key != nil {
			i = slices.IndexFunc(sites, func(s *roadSite) bool { return s.key != nil && *s.key == *key && near(s.first, e) })
		}
		if i < 0 {
			sites = append(sites, &roadSite{key: key, first: e, members: []MessageEvent{e}})
			continue
		}
		sites[i].members = append(sites[i].members, e)
	}
	out := make([]roadSite, len(sites))
	for i, s := range sites {
		// A site of more than one message is of works, closures and
		// restrictions only (its key's kinds): each has its severity.
		severity := func(e MessageEvent) int { return siteSeverity[e.Kind] }
		severest := slices.Clone(s.members)
		slices.SortStableFunc(severest, func(a, b MessageEvent) int { return cmp.Compare(severity(a), severity(b)) })
		s.shown = s.first
		if severest[0].Kind != s.first.Kind {
			s.shown = severest[0]
		}
		var ways []string
		for _, m := range s.members {
			if d := subtitleDirection(m.Subtitle); d != "" && !slices.Contains(ways, d) {
				ways = append(ways, d)
			}
		}
		s.bothDirections = len(ways) > 1 || swappedPair(s.members)
		out[i] = *s
	}
	return out
}

// AlongMessage is one message along the motorway as the page lists it: its
// kind, source, the families credited on it and its author (the publisher
// a relay names, else its source), its title, place and own words, its
// delay and window, whether it tells both directions and how many
// messages it folds, its point and the junction it lies at.
type AlongMessage struct {
	Kind, Family, Author string
	Credits              []string
	// Origins are its authors beside its family: the publishers the relays
	// that carry it name (UnknownAuthor for one they do not), and the other
	// sources that carry it. Each has to permit a change of its words.
	Origins       []string
	Title         string
	Place, Detail *string
	// DetailLines is Detail as the publisher breaks its lines, read by its
	// translation alone.
	DetailLines *string
	// WordsPhase is the phase of the works Detail is of.
	WordsPhase     *WordsPhase
	DelayS         *int
	Since, Until   *time.Time
	BothDirections bool
	Copies         int
	At             *geo.Point
	// ByCode is true when At is the point of the location code the publisher
	// gives, not a place it states.
	ByCode   bool
	Junction *Junction
	// Translation is Detail in the message language asked; nil when none
	// is asked, the language is German, or the message may not be
	// translated.
	Translation *translation.Result
	// TitleTranslation and PlaceTranslation are Title and Place so.
	TitleTranslation, PlaceTranslation *translation.Result
	// NoteRow is the row of the platform's road card Detail is shown on,
	// as its translation reads names from it (NoteRowOf): no page's place;
	// the street near StreetAt is set by the translation step.
	NoteRow translation.Row
	// StreetAt is the point whose nearest street names the message on the
	// card (StreetAsk); nil when the card asks none.
	StreetAt *geo.Point
}

// Bridge is one bridge's state: its name, closed or restricted, the
// publisher's words, its point and junction. NameBy is HeadlineByViaFrei for a
// name of ViaFrei's own (BridgeWord); empty for the publisher's.
type Bridge struct {
	Family, Name, State, Text string
	NameBy                    string
	// Origins are its other authors, as a message's.
	Origins []string
	At      *geo.Point
	// ByCode is a message's.
	ByCode   bool
	Junction *Junction
	// Translation is Text in the message language asked, as a message's.
	Translation *translation.Result
}

// BridgeWord is ViaFrei's own name of a bridge whose publisher gives none, or
// one that is left out.
const BridgeWord = "Brücke"

// Detour is a signed detour a message along the motorway names: its
// title, place, the roads it runs over, whether it is for some vehicles
// only, its point and junction.
type Detour struct {
	Family, Title string
	// Origins are its other authors, as a message's.
	Origins []string
	// ViaTranslation is Via in the message language asked; nil when none.
	ViaTranslation *translation.Result
	Place, Via     *string
	VehiclesOnly   bool
	At             *geo.Point
	// ByCode is a message's.
	ByCode   bool
	Junction *Junction
	// Title and Place in the message language asked, as a message's.
	TitleTranslation, PlaceTranslation *translation.Result
}

// PoliceSight is how current the police messages of one Land along the
// road are.
type PoliceSight struct {
	Land  string
	Sight ampel.Sight
}

// Messages are the messages along the motorway: the outcome, the items in
// the road's order (by their junction, one with none last), the signed
// detours, the police sight of each Land, how many relayed messages were
// left to their Land's source, whether the read was cut, and the families
// credited.
type Messages struct {
	Outcome    string
	Items      []AlongMessage
	Detours    []Detour
	Sight      []PoliceSight
	ToldByLand int
	Truncated  bool
	Credits    []string
}

// Bridges are the bridge states along the motorway and their credits.
type Bridges struct {
	Outcome string
	Items   []Bridge
	Credits []string
}

// creditsOf are the families credited on a message: its source, the
// sources folded into it, the publishers a relay names, and the location
// register for a message placed by its codes.
func creditsOf(e MessageEvent) []string {
	out := []string{e.Source}
	add := func(f string) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	for _, f := range e.Also {
		add(f)
	}
	for _, o := range e.Origins {
		if o != UnknownAuthor {
			add(o)
		}
	}
	if answers.Of(e.Source).ByLocationCode {
		add(TMCRegisterFamily)
	}
	return out
}

// authorsOf are the authors of a message beside its source: the publishers a
// relay names and every other source that carries it.
func authorsOf(e MessageEvent) []string { return append(slices.Clone(e.Origins), e.Also...) }

// policeSight is the police messages' sight of each Land, in the road's
// order: the best of the Land's own police source and the national relay,
// capped by an own source answered only while current; none when the road
// names no Land.
func policeSight(lands []string, checks map[string]ampel.Confirmation, at time.Time) []PoliceSight {
	coverage := map[string]ampel.Coverage{}
	var relays, currentOnly []string
	own := map[string][]string{}
	for _, source := range PoliceSightFamilies() {
		f := answers.Of(source)
		if f.CurrentOnly {
			currentOnly = append(currentOnly, source)
		}
		if f.Police == answers.PoliceRelay {
			relays = append(relays, source)
		} else if f.Land != "" {
			own[f.Land] = append(own[f.Land], source)
		}
	}
	for _, l := range lands {
		c := ampel.Coverage{Own: own[l], CurrentOnly: currentOnly}
		if slices.Contains(policeRelayLands, l) {
			c.Carried = relays
		}
		coverage[l] = c
	}
	out := []PoliceSight{}
	for _, s := range ampel.MessageSightOf(lands, coverage, func(f string) ampel.Sight {
		c, ok := checks[f]
		if !ok {
			return ampel.SightMissing
		}
		return ampel.ConfirmedSight(&c, at)
	}) {
		out = append(out, PoliceSight{Land: s.Land, Sight: s.State})
	}
	return out
}

// MessagesAlong are the messages, signed detours and bridge states along
// the motorway road as the page lists them, from the read at now.
func MessagesAlong(r MessagesRead, road string, at time.Time) (Messages, Bridges) {
	events, truncated := MessageEventsOf(r.Rows)
	own := slices.DeleteFunc(events, func(e MessageEvent) bool {
		return !isBridges(e.Source) && !isDetours(e.Source) && !namesMotorway(road, e)
	})
	relayed, toldByLand := applyRelayRule(own, r.Munis)
	m := Messages{Items: []AlongMessage{}, Detours: []Detour{}, Sight: policeSight(r.Lands, r.Checks, at), ToldByLand: toldByLand, Truncated: truncated, Credits: []string{}}
	b := Bridges{Items: []Bridge{}, Credits: []string{}}
	credit := func(to *[]string, fs []string) {
		for _, f := range fs {
			if !slices.Contains(*to, f) {
				*to = append(*to, f)
			}
		}
	}
	place := func(e MessageEvent) (*geo.Point, *Junction) {
		if e.Lat == nil || e.Lon == nil {
			return nil, nil
		}
		p := geo.Point{Lat: *e.Lat, Lon: *e.Lon}
		if i := NearestJunction(r.Exits, p); i >= 0 {
			j := r.Exits[i]
			return &p, &j
		}
		return &p, nil
	}
	var messages []MessageEvent
	// Every source read has a licence with an attribution (the platform's
	// licence check of each row passes them all).
	for _, e := range relayed {
		switch {
		case isBridges(e.Source):
			text := CleanRoadEntryText(e.DetailText, "")
			state := ampel.BridgeStateOf(text)
			if state == ampel.BridgeNone || text == nil {
				continue
			}
			name, by := e.What, ""
			if e.Untitled {
				name, by = BridgeWord, HeadlineByViaFrei
			}
			if n := CleanRoadEntryText(e.PlaceText, ""); n != nil {
				name, by = *n, ""
			}
			credit(&b.Credits, creditsOf(e))
			p, j := place(e)
			b.Items = append(b.Items, Bridge{Family: e.Source, Origins: authorsOf(e), Name: name, NameBy: by, State: string(state), Text: *text, At: p, ByCode: e.ByCode, Junction: j})
		case isDetours(e.Source) || e.Detour != nil:
			if !namesMotorway(road, e) && (e.Detour == nil || e.Detour.Via == nil || !strings.Contains(*e.Detour.Via, road)) {
				continue
			}
			credit(&m.Credits, creditsOf(e))
			p, j := place(e)
			d := Detour{Family: e.Source, Origins: authorsOf(e), Title: now.EventTitle(e.Event), Place: CleanRoadEntryText(e.PlaceText, ""), At: p, ByCode: e.ByCode, Junction: j}
			if e.Detour != nil {
				d.Via, d.VehiclesOnly = e.Detour.Via, e.Detour.VehiclesOnly
			}
			m.Detours = append(m.Detours, d)
		default:
			messages = append(messages, e)
		}
	}
	slices.SortStableFunc(messages, func(a, b MessageEvent) int { return a.Rank - b.Rank })
	for _, s := range foldRoadSites(messages) {
		e := s.shown
		var lines []string
		for _, mm := range s.members {
			credit(&lines, creditsOf(mm))
		}
		credit(&m.Credits, lines)
		author := e.Source
		if len(e.Origins) > 0 && e.Origins[0] != UnknownAuthor {
			author = e.Origins[0]
		}
		p, j := place(e)
		m.Items = append(m.Items, AlongMessage{Kind: e.Kind, Family: e.Source, Author: author, Origins: authorsOf(e), Credits: lines, Title: now.EventTitle(e.Event),
			Place: CleanRoadEntryText(e.PlaceText, ""), Detail: e.DetailText, DetailLines: e.DetailLines, WordsPhase: e.WordsPhase, DelayS: e.DelayS, Since: e.Since, Until: e.Until,
			BothDirections: s.bothDirections, Copies: len(s.members), At: p, ByCode: e.ByCode, Junction: j,
			NoteRow: NoteRowOf(e.Event, e.PlaceText, "", "", s.bothDirections), StreetAt: StreetAsk(e.Event, e.PlaceText)})
	}
	order := func(j *Junction) int {
		if j == nil || j.Order == nil {
			return math.MaxInt
		}
		return *j.Order
	}
	slices.SortStableFunc(m.Items, func(a, b AlongMessage) int { return cmp.Compare(order(a.Junction), order(b.Junction)) })
	m.Outcome, b.Outcome = OutcomeEmpty, OutcomeEmpty
	if len(m.Items) > 0 || len(m.Detours) > 0 {
		m.Outcome = OutcomeOK
	}
	if len(b.Items) > 0 {
		b.Outcome = OutcomeOK
	}
	return m, b
}
