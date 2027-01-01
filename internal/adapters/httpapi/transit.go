package httpapi

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/text/unicode/norm"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The public-transport operations (FR-TRANSIT).

// ---------------------------------------------------------------- departures

// The board's bounds: the platform's departure board (one day per answer,
// fifteen rows a person reads).
const (
	boardMinMinutes     = 5
	boardMaxMinutes     = 1440
	boardDefaultMinutes = 60
	boardDefaultRows    = 10
)

// DeparturesInput is the input of listStationDepartures.
type DeparturesInput struct {
	StationID   string    `path:"stationId" minLength:"1" maxLength:"120" example:"1:de:05315:11201" doc:"The station: its id as listStations answers it, DB's register number, an EVA number or its station page slug (koeln-hbf), as listStations answers it and listCatalogue kind=stations names it, as getStationPage takes it; a slug the station had before a rename answers too, and a slug no station has had, or a number no register station has, is not found."`
	From        time.Time `query:"from" doc:"Start of the window (RFC 3339 with an offset); default: now. The board lists the departures planned from it."`
	DurationMin int       `query:"duration_min" minimum:"5" maximum:"1440" doc:"Length of the window in minutes; default 60. To look further ahead, move from rather than widen the window."`
	Modes       []string  `query:"modes" maxItems:"7" doc:"Keep only these modes (comma-separated): rail, sbahn, subway, tram, bus, ferry, other. Default: every mode."`
	Categories  []string  `query:"categories" maxItems:"20" doc:"Keep only trains of these categories (comma-separated, as the timetable writes them: ICE, IC, RE, RB, S). Default: every departure."`
	Limit       int       `query:"limit" minimum:"1" maximum:"40" doc:"Most departures to return, earliest first; default 10. At most transit.board_max_rows (40 by default, as the platform's station board shows at most 40 rows): a larger limit answers that many."`
	Direction   string    `query:"direction" enum:"departures,arrivals" default:"departures" doc:"arrivals: the trips arriving at the station in the window instead of those leaving it; each row's plannedAt, expectedAt, delayMin, platform and cancelled are the arrival's, and origin names where the trip comes from. A trip that starts here is no arrival, one that ends here no departure. Without it, or departures, the answer is unchanged."`
	Travel      string    `query:"travel" enum:"long,regional,sbahn,subway,tram,bus,sev" doc:"Only the rows of this board travel mode, as a passenger reads the board: long (long-distance trains), regional, sbahn, subway, tram, bus, sev (rail replacement buses, and a train's line served from a bus stand of a station with a track register). Finer than modes, which cannot tell a long-distance train from a regional one or a rail replacement bus from a bus. Without it the answer is unchanged."`
	Platform    string    `query:"platform" pattern:"^[sb]?[0-9]{1,3}[a-z]?$" doc:"Only the rows leaving from (arriving at) this place of the station, or moved away from it: a track number with an optional letter (5, 5a), a Steig prefixed s (s12) or a Bussteig prefixed b (b85), as window.choices.places names them. A place the chosen travel mode does not use is dropped (named in window.choices.dropped with choices=true); every row of the mode is then kept. Without it the answer is unchanged."`
	To          string    `query:"to" minLength:"1" maxLength:"40" doc:"Only the rows whose destination (on direction=arrivals: origin) contains this name, compared without case and diacritics and with the German spellings of umlauts (ae, oe, ue, ss) as the same. Without it the answer is unchanged."`
	Line        string    `query:"line" pattern:"^[\\p{L}\\p{N}][\\p{L}\\p{N} ./+-]{0,15}$" doc:"Only the rows of this line, compared without case and spaces (U2, Tram M4, S 1). Without it the answer is unchanged."`
	Issues      bool      `query:"issues" doc:"true: only the disrupted rows, a row cancelled, at least 5 minutes late or moved to another platform. With it, the board reads the DB station's track register and step-free tracks, as travel, platform and step_free do, and credits the families they come from."`
	Choices     bool      `query:"choices" doc:"true: window.choices states what each choice of the filters would keep. Without it choices is null and the answer is unchanged."`
	StepFree    bool      `query:"step_free" doc:"true: only the rows of a track reachable step-free now, a platform DB's station inventory calls step-free whose lift is in service or that needs none; an unknown lift state does not count. Without it the answer is unchanged."`
	modes       []transit.Mode
}

// Resolve reads the modes (huma calls it after the schema checks).
func (in *DeparturesInput) Resolve(huma.Context) []error {
	for _, m := range in.Modes {
		mode := transit.MapMode(m)
		if string(mode) != m {
			return []error{&huma.ErrorDetail{Location: "query.modes", Message: "unknown mode", Value: m}}
		}
		in.modes = append(in.modes, mode)
	}
	return nil
}

// Departure is one departure of a board.
type Departure struct {
	ID              string     `json:"id" doc:"The journey and the call: one train calling twice at the station is two rows."`
	JourneyID       string     `json:"journeyId" doc:"The trip and its service day."`
	Line            *string    `json:"line" nullable:"true" doc:"The line as signed (RE 5, S 6, 120); null when the timetable names none."`
	LineColor       *string    `json:"lineColor" nullable:"true" pattern:"^#[0-9A-F]{6}$" example:"#E3000F" doc:"The line's colour as its timetable states it, #RRGGBB; null when it states none or no colour."`
	LineTextColor   *string    `json:"lineTextColor" nullable:"true" pattern:"^#[0-9A-F]{6}$" example:"#FFFFFF" doc:"The colour of text drawn on the line's colour, as its timetable states it, #RRGGBB; null when it states none or no colour."`
	Mode            string     `json:"mode" doc:"The mode of transport. Open enumeration (rail, sbahn, subway, tram, bus, ferry, other); treat an unknown value as other."`
	RouteType       int        `json:"routeType" doc:"The timetable's route type code, basic or extended (3 bus, 2 and 100-199 rail, 109 S-Bahn)."`
	TrainNumber     *string    `json:"trainNumber" nullable:"true" doc:"The train's number; null off the railway or when not published."`
	OtherNames      []string   `json:"otherNames,omitempty" example:"[\"ICE 853\"]" doc:"The further names of a train DB lists under several numbers: coupled trains (ICE 843 and ICE 853), and the groups of through coaches of a night train. One departure, told once; two of one line are told apart by category and number (S 6947 beside S 1). Absent for every other train."`
	Category        *string    `json:"category" nullable:"true" doc:"The train category (ICE, RE, S) where a live source names it, and for a long-distance train where its line says it or a board of the railway names the train by its number on that day; null otherwise, never guessed from the number."`
	Destination     *string    `json:"destination" nullable:"true" doc:"Where the trip goes: its headsign, else its last stop; null when neither is known."`
	PlannedAt       time.Time  `json:"plannedAt" doc:"The planned departure."`
	PlannedAtLocal  string     `json:"plannedAtLocal" format:"date-time" doc:"plannedAt in Europe/Berlin time."`
	Platform        *string    `json:"platform" nullable:"true" doc:"The live platform where one is reported, else the planned one; null when none is known."`
	PlannedPlatform *string    `json:"plannedPlatform" nullable:"true" doc:"The planned platform; null when the timetable names none."`
	PlatformChanged bool       `json:"platformChanged" doc:"True when a live source reports a platform other than the planned one."`
	Realtime        bool       `json:"realtime" doc:"True when a live figure stands for this departure."`
	RealtimeSource  *string    `json:"realtimeSource" nullable:"true" doc:"The live source family the figure is from; null without one."`
	Cancelled       bool       `json:"cancelled" doc:"True when a live source reports the departure cancelled."`
	DelayMin        *int       `json:"delayMin" nullable:"true" doc:"The live delay in whole minutes (negative: early); null without a figure."`
	ExpectedAt      *time.Time `json:"expectedAt" nullable:"true" doc:"The expected departure; null without a figure."`
	NoForecast      bool       `json:"noForecast" doc:"True when a live source holds the departure but gives no figure for it."`
	Origin          *string    `json:"origin" nullable:"true" doc:"On an arrivals row (direction=arrivals): the trip's first stop as its timetable names it; null on a departures row and where the timetable names none."`
	SourceFamily    string     `json:"sourceFamily" doc:"The timetable's source family; every family a row draws on is credited in meta.attribution."`
}

// BoardStation is the station a board is of.
type BoardStation struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Location Position `json:"location"`
	StopCode *string  `json:"stopCode" nullable:"true" doc:"The national stop code (DHID); null when none is recorded."`
	StopIDs  []string `json:"stopIds" doc:"The stops the board reads: the station first, then each of its stop points (its platforms), as the platform's departure board states them."`
	Slug     *string  `json:"slug" nullable:"true" example:"koeln-hbf" doc:"The page slug of the DB station the stop is (DB StaDa): its current one, as the station page is reached by it (getStationPage, listStationDepartures and listStationFacilities take it as stationId); null for a stop that is no DB station."`
}

// BoardWindow is the window a board covers and what it holds.
type BoardWindow struct {
	From       time.Time `json:"from" doc:"Start of the window."`
	FromLocal  string    `json:"fromLocal" format:"date-time" doc:"from in Europe/Berlin time."`
	Until      time.Time `json:"until" doc:"End of the window (excluded)."`
	UntilLocal string    `json:"untilLocal" format:"date-time" doc:"until in Europe/Berlin time."`
	Matched    int       `json:"matched" doc:"Departures of the asked modes and categories in the window; more than listed when meta.page.hasMore."`
	MatchedAll int       `json:"matchedAll" doc:"Departures of every mode and category in the window."`
	Dropped    []Dropped `json:"dropped" doc:"Departures the mode and category filter left out, per route type; empty when it left none out."`
	// TimetableUntil and TimetableLoadedAt are the loaded timetable's reach.
	TimetableUntil    *time.Time    `json:"timetableUntil" nullable:"true" doc:"End of the loaded timetable's last service day (the Berlin midnight after it, excluded): no planned departure is known from then on. Null when no timetable is loaded."`
	TimetableLoadedAt *time.Time    `json:"timetableLoadedAt" nullable:"true" doc:"When the timetable was loaded; null when no load is recorded."`
	Choices           *BoardChoices `json:"choices" doc:"With choices=true, what each choice of the board's filters (travel, platform, to, line, issues, step_free) would keep in the window, so a board can offer only the choices that keep a row, each with its count, without reading every row; null without it."`
}

// BoardChoices is what each choice of the board's filters would keep, each
// counted under the other choices, over the rows of the asked modes and
// categories.
type BoardChoices struct {
	Total        int                 `json:"total" minimum:"0" doc:"The window's rows before any filter."`
	Travel       []TravelChoice      `json:"travel" doc:"Each travel mode present, with the rows it keeps under the other choices, in the board's order."`
	Places       []PlaceChoice       `json:"places" doc:"Each place of the chosen travel mode (every mode without one) with the rows it keeps: tracks and plain values first, then Steige, then Bussteige, by number."`
	Destinations []DestinationChoice `json:"destinations" doc:"The most frequent destinations (on direction=arrivals: origins) under the other choices, at most 5, most rows first; empty when fewer than 3 are distinct."`
	Names        []string            `json:"names" maxItems:"40" doc:"Every destination (origin) name the rows under the other choices run to, in German order, at most 40: the name box's suggestions."`
	Issues       int                 `json:"issues" minimum:"0" doc:"The rows issues=true would keep under the other choices."`
	StepFree     *int                `json:"stepFree" nullable:"true" minimum:"0" doc:"The rows step_free=true would keep under the other choices; null when the station's step-free tracks are not known (no DB station, or no platform inventory)."`
	Dropped      *DroppedPlace       `json:"dropped" doc:"The chosen place, when the chosen travel mode does not use it: the platform filter was dropped and every row of the mode is kept; null otherwise."`
}

// TravelChoice is one travel mode and its rows.
type TravelChoice struct {
	Mode string `json:"mode" enum:"long,regional,sbahn,subway,tram,bus,sev"`
	N    int    `json:"n" minimum:"0"`
}

// PlaceChoice is one place of the station and its rows.
type PlaceChoice struct {
	Value string `json:"value" doc:"The place as the platform parameter takes it (8, s12, b85)."`
	Kind  string `json:"kind" enum:"track,stop,stand,plain" doc:"track: a station track of the register; stop: a tram or U-Bahn platform (Steig); stand: a bus stand (Bussteig); plain: a value said as the timetable writes it."`
	Key   string `json:"key" doc:"The place's number with its letter (8, 12, 85)."`
	N     int    `json:"n" minimum:"0"`
}

// DestinationChoice is one destination and its rows.
type DestinationChoice struct {
	Name string `json:"name"`
	N    int    `json:"n" minimum:"0"`
}

// DroppedPlace is a chosen place the chosen travel mode does not use.
type DroppedPlace struct {
	Value string  `json:"value"`
	Kind  *string `json:"kind,omitempty" doc:"Its kind, when another mode uses it."`
	Key   *string `json:"key,omitempty" doc:"Its key, when another mode uses it."`
}

// Dropped counts the departures of one route type a filter left out.
type Dropped struct {
	Code  string `json:"code" doc:"The route type code, as text."`
	Count int    `json:"count"`
}

// Board is the data of listStationDepartures.
type Board struct {
	Station    BoardStation `json:"station"`
	Window     BoardWindow  `json:"window"`
	Departures []Departure  `json:"departures"`
}

// DeparturesQuery is meta.query of listStationDepartures.
type DeparturesQuery struct {
	Modes      []string `json:"modes" doc:"The modes asked; empty for every mode."`
	Categories []string `json:"categories" doc:"The categories asked; empty for every departure."`
}

// DeparturesMeta is the meta member of listStationDepartures.
type DeparturesMeta struct {
	DataMeta
	Page  Page            `json:"page"`
	Query DeparturesQuery `json:"query"`
}

// DeparturesEnvelope is the enveloped answer of listStationDepartures.
type DeparturesEnvelope struct {
	Data  Board          `json:"data"`
	Meta  DeparturesMeta `json:"meta"`
	Links Links          `json:"links"`
}

// DeparturesOutput is the response of listStationDepartures.
type DeparturesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         DeparturesEnvelope
}

func registerDepartures(api huma.API, s *server, op huma.Operation) {
	op.Summary = "A station's departure board"
	op.Description = "The departures planned from the station in the window, as a departure board shows them: calls a passenger can board, of trips that go on beyond the station (a trip's last call is an arrival); one line to one destination at one instant once, whatever stop of the station published it; one destination from one platform at one instant once, whatever the line is called; earliest first, then by line. Each row carries the newest live figure the platform holds for it (delay, cancellation, platform change). Needs the scope transit."
	featureResponses(api, &op, "No station with this id.")
	op.Extensions[counterpartExtension] = "departure board"
	huma.Register(api, op, func(ctx context.Context, in *DeparturesInput) (*DeparturesOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		from := in.From
		if from.IsZero() {
			from = s.at()
		}
		minutes, limit := in.DurationMin, in.Limit
		if minutes == 0 {
			minutes = boardDefaultMinutes
		}
		if limit == 0 {
			limit = boardDefaultRows
		}
		limit = min(limit, s.cfg.Transit.BoardMaxRows)
		q := transit.DepartureQuery{StationID: in.StationID, From: from, Window: time.Duration(minutes) * time.Minute,
			Modes: in.modes, Categories: in.Categories, Limit: limit, Arrivals: in.Direction == "arrivals",
			Filter: transit.BoardFilter{Travel: in.Travel, Platform: in.Platform, To: transit.CleanTo(in.To), Line: lineOf(in.Line),
				Issues: in.Issues, StepFree: in.StepFree}, Choices: in.Choices}
		b, err := s.features.Departures(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		until := from.Add(q.Window)
		data := Board{
			Station: BoardStation{ID: b.Station.ID, Name: b.Station.Name, Location: position(b.Station.Location), StopCode: b.Station.NationalCode, StopIDs: stopIDs(b.Station), Slug: b.Station.Slug},
			Window: BoardWindow{From: from.UTC(), FromLocal: local(from), Until: until.UTC(), UntilLocal: local(until),
				Matched: b.Matched, MatchedAll: b.MatchedAll, Dropped: dropped(b.Dropped),
				TimetableUntil: utc(b.Reach.Until), TimetableLoadedAt: utc(b.Reach.LoadedAt)},
			Departures: make([]Departure, len(b.Items)),
		}
		if in.Choices {
			c := choicesOf(b.Choices)
			data.Window.Choices = &c
		}
		for i, d := range b.Items {
			data.Departures[i] = departureRow(d)
		}
		modes := make([]string, len(in.modes))
		for i, m := range in.modes {
			modes[i] = string(m)
		}
		cats := in.Categories
		if cats == nil {
			cats = []string{}
		}
		return &DeparturesOutput{CacheControl: noStore, Body: DeparturesEnvelope{
			Data: data,
			Meta: DeparturesMeta{
				DataMeta: s.dataMeta(ctx, b.Families, b.At, b.Partial, partialDetail),
				Page:     Page{Limit: limit, HasMore: b.HasMore},
				Query:    DeparturesQuery{Modes: modes, Categories: cats},
			},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// lineOf is the line filter as today's board reads it: NFC, runs of space
// one, trimmed.
func lineOf(s string) string {
	return strings.Join(strings.Fields(norm.NFC.String(s)), " ")
}

// choicesOf is the board's choices as the answer states them.
func choicesOf(c transit.BoardChoices) BoardChoices {
	out := BoardChoices{Total: c.Total, Travel: make([]TravelChoice, len(c.Travel)), Places: make([]PlaceChoice, len(c.Places)),
		Destinations: make([]DestinationChoice, len(c.Destinations)), Names: c.Names, Issues: c.Issues, StepFree: c.StepFree}
	for i, x := range c.Travel {
		out.Travel[i] = TravelChoice{Mode: x.Value, N: x.N}
	}
	for i, x := range c.Places {
		out.Places[i] = PlaceChoice{Value: x.Value, Kind: x.Kind, Key: x.Key, N: x.N}
	}
	for i, x := range c.Destinations {
		out.Destinations[i] = DestinationChoice{Name: x.Value, N: x.N}
	}
	if d := c.Dropped; d != nil {
		out.Dropped = &DroppedPlace{Value: d.Value}
		if d.Kind != "" {
			kind, key := d.Kind, d.Key
			out.Dropped.Kind, out.Dropped.Key = &kind, &key
		}
	}
	return out
}

// dropped lists the filter's counts by route type, in code order.
func dropped(by map[int]int) []Dropped {
	codes := make([]int, 0, len(by))
	for c := range by {
		codes = append(codes, c)
	}
	sort.Ints(codes)
	out := make([]Dropped, len(codes))
	for i, c := range codes {
		out[i] = Dropped{Code: strconv.Itoa(c), Count: by[c]}
	}
	return out
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// ------------------------------------------------------------------ stations

// StationsInput is the input of listStations.
type StationsInput struct {
	Q       string `query:"q" minLength:"2" maxLength:"60" example:"Köln Hbf" doc:"A station name, or part of it, as typed: case, umlauts written out (koeln for Köln), accents and punctuation do not matter."`
	Code    string `query:"code" minLength:"3" maxLength:"40" example:"8000207" doc:"A station code: the railway's EVA number or the national stop code (DHID); the station that carries it. At least one of q, code and at."`
	At      string `query:"at" pattern:"^-?[0-9]{1,3}(\\.[0-9]+)?,-?[0-9]{1,3}(\\.[0-9]+)?$" example:"50.943,6.959" doc:"A position: lat,lon in decimal degrees (WGS 84). With q, the name search within radius_m of it. At least one of q and at."`
	RadiusM int    `query:"radius_m" minimum:"1" maximum:"50000" doc:"Search radius around at, in metres. Default: geo.default_radius_m. Ignored without at."`
	Limit   int    `query:"limit" minimum:"1" maximum:"60" doc:"Most stations to return. Default: pagination.default_limit."`
	Area    string `query:"area" pattern:"^(0[1-9]|1[0-6])([0-9]{3})?$" example:"05315" doc:"Only the stations of an area: its official region code, two digits a Land (01 to 16), five a Kreis or kreisfreie Stadt, as listPlaces or describeLocation give it. It narrows q, code or at, and is no search of its own; a station whose district is unknown is left out."`
	Railway bool   `query:"railway" doc:"Only the railway stations: those of the DB station register, which carry an EVA number (eva), as the platform's train departures and station facilities checks resolve a station name. Without it a stop of the same name and no EVA number may come first (Frankfurt (Main) Hauptbahnhof is a bus stop's name too). It narrows q, code or at, and is no search of its own; when q is read as a town and a stop in it, only the town's DB stations are listed and paged."`
	point   *geo.Point
}

// Resolve reads the position and requires q or at (huma calls it after the
// schema checks).
func (in *StationsInput) Resolve(huma.Context) []error {
	if in.At == "" {
		if in.Q == "" && in.Code == "" {
			return []error{&huma.ErrorDetail{Location: "query.q", Message: "q, code or at is required"}}
		}
		return nil
	}
	p, err := geo.ParsePoint(in.At)
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.at", Message: err.Error(), Value: in.At}}
	}
	in.point = &p
	return nil
}

// Station is one item of listStations.
type Station struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Location     Position `json:"location"`
	StopCode     *string  `json:"stopCode" nullable:"true" doc:"The national stop code (DHID); null when none is recorded."`
	Eva          *string  `json:"eva" nullable:"true" example:"8011160" doc:"The railway's main station number (EVA, DB StaDa), as getTrainBoard and the train_board live refresh take it; null for a stop that is no DB station."`
	EvaNumbers   []string `json:"evaNumbers" doc:"Every EVA number of the DB station, the main one first, each once; empty for a stop that is no DB station. A station of several parts (Berlin Hbf) files each part's trains under the part's own number, so a departure board of the station asks each."`
	DistrictCode *string  `json:"districtCode" nullable:"true" doc:"The official code (AGS) of the district the station lies in; null when unknown."`
	Modes        []string `json:"modes" doc:"The modes of transport that serve the station. Open enumeration (rail, sbahn, subway, tram, bus, ferry, other: rail is every train but the S-Bahn); treat an unknown value as other."`
	DistanceM    *int     `json:"distanceM" nullable:"true" doc:"Distance from at, in metres; null when the question named no position."`
	SourceFamily string   `json:"sourceFamily" doc:"The source family of the item; its attribution is in meta.attribution."`
	Slug         *string  `json:"slug" nullable:"true" example:"koeln-hbf" doc:"The page slug of the DB station the stop is (DB StaDa): its current one, as the station page is reached by it (getStationPage, listStationDepartures and listStationFacilities take it as stationId); null for a stop that is no DB station."`
	TownNamed    *string  `json:"townNamed,omitempty" example:"Münster" doc:"Only where q is the bare name of a town (Münster, Frankfurt, Munich) and this station is what such a name means: the town's official name. One station with it is the one meant, the town's main station, and stands first but for a stop whose whole name q is. Several with it are those to choose between, of a town without a main station or of several towns of the name, the largest town and the highest station category first: ask which one is meant. Absent from every other station."`
}

// StationsQuery is meta.query of listStations: the input actually answered.
type StationsQuery struct {
	Q       *string   `json:"q" nullable:"true" doc:"The text searched for; null for none."`
	Code    *string   `json:"code" nullable:"true" doc:"The station code asked; null for none."`
	At      *Position `json:"at" doc:"The position searched around; null for none."`
	RadiusM *int      `json:"radiusM" nullable:"true" doc:"The radius around at; null without at."`
	Area    *string   `json:"area" nullable:"true" example:"05315" doc:"The area the stations were kept to; null for none."`
	Railway bool      `json:"railway" doc:"Whether only the railway stations were kept."`
}

// StationsMeta is the meta member of listStations.
type StationsMeta struct {
	DataMeta
	Page  Page          `json:"page"`
	Query StationsQuery `json:"query"`
}

// StationsEnvelope is the enveloped answer of listStations.
type StationsEnvelope struct {
	Data  []Station    `json:"data"`
	Meta  StationsMeta `json:"meta"`
	Links Links        `json:"links"`
}

// StationsOutput is the response of listStations.
type StationsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         StationsEnvelope
}

func registerStations(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Find stations by name or near a position"
	op.Description = "The stations whose name contains q: those of that name first, then those that start with it, then the others, and of each those the loaded timetable has a departure or arrival for before those it has none for, then by name; the letters an operator puts before a name (S, U, S+U) and the spellings Hbf and Hauptbahnhof do not matter. Before them all stands the main station of the town whose bare name q is (townNamed), by the station register's categories and the size of the towns of that name, never one the loaded timetable has nothing for; where the town has none, or towns of the name are alike, the stations to choose between. Or the stations within the radius of at, nearest first; or, with both, the stations named so within the radius, nearest first. Ties go by name, then id. area keeps any of these to one Land or Kreis. It answers a search field's suggestions as the user types (limit 8) as well as a full search. Needs the scope transit."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *StationsInput) (*StationsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := transit.Query{Text: in.Q, Code: in.Code, At: in.point, Limit: s.limit(in.Limit), Area: in.Area, Railway: in.Railway}
		query := StationsQuery{Railway: in.Railway}
		if in.Area != "" {
			query.Area = &in.Area
		}
		if in.Q != "" {
			query.Q = &in.Q
		}
		if in.Code != "" {
			query.Code = &in.Code
		}
		if in.point != nil {
			q.RadiusM = s.radius(in.RadiusM)
			p := position(*in.point)
			query.At, query.RadiusM = &p, &q.RadiusM
		}
		a, err := s.features.Stations(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		data := stations(a)
		return &StationsOutput{CacheControl: noStore, Body: StationsEnvelope{
			Data: data,
			Meta: StationsMeta{
				DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
				Page:     Page{Limit: q.Limit, HasMore: a.HasMore},
				Query:    query,
			},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// stations are the stations of a station answer.
func stations(a features.Answer[transit.Station]) []Station {
	data := make([]Station, len(a.Items))
	for i, v := range a.Items {
		data[i] = station(v)
	}
	return data
}

// station is the answer of one station.
func station(v transit.Station) Station {
	modes := make([]string, len(v.Modes))
	for j, m := range v.Modes {
		modes[j] = string(m)
	}
	return Station{
		ID: v.ID, Name: v.Name, Location: position(v.Location), StopCode: v.NationalCode,
		DistrictCode: v.RegionCode, Modes: modes, DistanceM: v.DistanceM, SourceFamily: v.Family,
		Eva: v.EVA, EvaNumbers: append([]string{}, v.EVANumbers...), Slug: v.Slug, TownNamed: v.TownNamed,
	}
}

// departureRow is the answer of one departure.
func departureRow(d transit.Departure) Departure {
	return Departure{
		ID: d.JourneyID + "/" + strconv.Itoa(d.CallOrder), JourneyID: d.JourneyID, Line: d.Line, LineColor: d.LineColor,
		LineTextColor: d.LineTextColor, Mode: string(d.Mode),
		RouteType: d.RouteType, TrainNumber: d.TrainNumber, OtherNames: d.OtherNames, Category: d.Category, Destination: d.Destination,
		PlannedAt: d.PlannedAt.UTC(), PlannedAtLocal: local(d.PlannedAt), Platform: d.Platform,
		PlannedPlatform: d.PlannedPlatform, PlatformChanged: d.PlatformChanged, Realtime: d.Live,
		RealtimeSource: d.Source, Cancelled: d.Cancelled, DelayMin: d.DelayMin, ExpectedAt: utc(d.ExpectedAt),
		NoForecast: d.NoForecast, SourceFamily: d.Family, Origin: d.Origin,
	}
}

// stopIDs is the family a board states, never null: the station alone when
// none was read.
func stopIDs(st transit.Station) []string {
	if len(st.StopIDs) == 0 {
		return []string{st.ID}
	}
	return st.StopIDs
}
