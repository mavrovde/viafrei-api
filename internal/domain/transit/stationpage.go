package transit

import (
	"cmp"
	"regexp"
	"slices"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// The station page, as today's describe_station builds it from the page's
// reads: the register's record, the rail lamp over the board, the
// step-free platforms now, the lifts, the platforms, the board, the alerts
// and DB's facility flags.
const (
	PageDepartures    = 10
	PageDeparturesMax = 50
)

// StationRecord is DB's register row of a station:
// its address, category, Land, EVA numbers, page slug, stepless access,
// facility flags and point, and the family that lists it.
type StationRecord struct {
	StationNo      string
	Name           string
	EVANo          *string
	EVANumbers     []string
	DS100          *string
	IFOPT          *string
	Slug           *string
	Street         *string
	Zipcode        *string
	City           *string
	Land           *string
	Municipality   *string
	Category       *int
	SteplessAccess *string
	StopPlaceID    *string
	At             *geo.Point
	SeenAt         time.Time
	Family         string
	// Flags are the facilities the register says the station has, Lacks those
	// it says it has not (FacilityFlags); one in neither is not stated.
	Flags, Lacks []string
	// Service is the register's word on its staff and telephone.
	Service StationService
	// OSMDecided is set for a timetable station whose page exists only
	// because of the OpenStreetMap match (OSMStationsFamily); the register
	// answers such a row only to families holding the match's family.
	OSMDecided bool
	// LastReported is when its source last listed it, once it does no longer
	// and still answers its page (pages.gone_after); nil while it lists it.
	LastReported *time.Time
}

// FacilityFlags are DB's facility flags in the page's order, as the
// register names them.
var FacilityFlags = []string{"parking", "bicycleParking", "localPublicTransport", "publicFacilities", "lockerSystem", "taxiRank",
	"travelNecessities", "wifi", "travelCentre", "railwayMission", "dbLounge", "lostAndFound", "carRental"}

// StationAlertRow is one alert in force near a station: its message key,
// headline, the lines, stops and Kreise it names, its end and the families
// that carry the message. Messages is how many messages the read's Told
// rule matches, before its limit (the same on each row).
type StationAlertRow struct {
	ID         string
	MessageKey string
	Header     string
	Until      *time.Time
	Lines      []string
	StopIDs    []string
	Kreise     []string
	CarriedBy  []string
	Family     string
	Messages   int
}

// StationAlertsQuery asks for the alerts in force at Now naming one of the
// stops IDs, or one of Lines within the Kreis; at most Limit rows, those
// naming a stop first (transit.alerts_read). Told are the line and Kreis
// pairs each stop is told an alert by (its own lines within its own
// Kreise): the rows' Messages count the messages naming one of IDs or
// placed in a pair's Kreis naming its line, exactly the messages some stop
// is told.
type StationAlertsQuery struct {
	Now   time.Time
	IDs   []string
	Lines []string
	Kreis []string
	Limit int
	Told  []KreisLine
}

// KreisLine is a line within a Kreis.
type KreisLine struct{ Kreis, Line string }

// KreisLines are the pairs of each of kreise with each of lines, sorted,
// each once.
func KreisLines(kreise, lines []string) []KreisLine {
	out := []KreisLine{}
	for _, k := range kreise {
		for _, l := range lines {
			if p := (KreisLine{k, l}); !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	slices.SortFunc(out, func(a, b KreisLine) int { return cmp.Or(cmp.Compare(a.Kreis, b.Kreis), cmp.Compare(a.Line, b.Line)) })
	return out
}

// StationAlert is one message as the station is told it (today's
// stationAlertMessages): the primary source's words, the station's lines it
// names, whether it names one of the station's stops.
type StationAlert struct {
	Header    string
	Lines     []string
	AtStation bool
	Until     *time.Time
	CarriedBy []string
	// Translation is Header in the message language asked; nil when none is
	// asked or a family that carries it may not be translated.
	Translation *translation.Result
}

// StationAlerts folds the rows into messages: a row naming neither a stop
// nor a line of the station is not the station's; rows sharing a message
// key are one message, the key's own row's words; at-station messages first.
func StationAlerts(rows []StationAlertRow, ids, lines []string) []StationAlert {
	type msg struct {
		StationAlert
		primary bool
	}
	var order []string
	by := map[string]*msg{}
	for _, a := range rows {
		at := slices.ContainsFunc(a.StopIDs, func(s string) bool { return slices.Contains(ids, s) })
		var named []string
		for _, l := range a.Lines {
			if slices.Contains(lines, l) {
				named = append(named, l)
			}
		}
		if !at && len(named) == 0 {
			continue
		}
		own := a.ID == a.MessageKey
		m, ok := by[a.MessageKey]
		if !ok {
			m = &msg{StationAlert{Header: a.Header, Until: a.Until, Lines: []string{}}, own}
			by[a.MessageKey] = m
			order = append(order, a.MessageKey)
		}
		if own && !m.primary {
			m.Header, m.Until, m.primary = a.Header, a.Until, true
		}
		m.AtStation = m.AtStation || at
		for _, l := range named {
			if !slices.Contains(m.Lines, l) {
				m.Lines = append(m.Lines, l)
			}
		}
		for _, c := range a.CarriedBy {
			if !slices.Contains(m.CarriedBy, c) {
				m.CarriedBy = append(m.CarriedBy, c)
			}
		}
	}
	german := collate.New(language.German, collate.Numeric)
	out := make([]StationAlert, 0, len(order))
	for _, k := range order {
		m := by[k].StationAlert
		slices.SortFunc(m.Lines, german.CompareString)
		slices.Sort(m.CarriedBy)
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b StationAlert) int { return cmp.Compare(boolInt(b.AtStation), boolInt(a.AtStation)) })
	return out
}

// KreisOfStopID is the five-digit Kreis key a DHID names (de:05315:11201
// is 05315), as the platform's stations card reads a stop's Kreis; "" for
// an id that is no DHID.
func KreisOfStopID(id string) string {
	if m := dhidKreis.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return ""
}

// StopKreise are the Kreise a stop's ids name, each once, in id order.
func StopKreise(s NearStop) []string {
	kreise := []string{}
	for _, id := range s.StopIDs {
		if k := KreisOfStopID(id); k != "" && !slices.Contains(kreise, k) {
			kreise = append(kreise, k)
		}
	}
	return kreise
}

var dhidKreis = regexp.MustCompile(`^de:(\d{5}):`)

// StopAlerts are the alerts of rows a listed stop is told, as the
// platform's stations card matches them: a message naming one of the
// stop's ids, or one of its lines where the alert is placed in the stop's
// Kreis (a line name is not unique across the country); one per message
// (StationAlerts), those naming the stop first.
func StopAlerts(rows []StationAlertRow, s NearStop) []StationAlert {
	kreise := StopKreise(s)
	own := make([]StationAlertRow, 0, len(rows))
	for _, a := range rows {
		named := slices.ContainsFunc(a.StopIDs, func(id string) bool { return slices.Contains(s.StopIDs, id) })
		if !named && !slices.ContainsFunc(a.Kreise, func(k string) bool { return slices.Contains(kreise, k) }) {
			a.Lines = nil
		}
		own = append(own, a)
	}
	return StationAlerts(own, s.StopIDs, s.Lines)
}
