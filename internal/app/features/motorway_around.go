package features

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/mapframe"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/streets"
	"github.com/mavrovde/viafrei-api/internal/domain/vg250"
)

// AroundQuery asks what lies around a position on a motorway: the road, the
// position (a cell of the grid, or a chosen Gemeinde by its key), the radius
// in metres, the stretch the address chose (both empty: none) and the
// carriageway by its compass word (empty or both: none).
type AroundQuery struct {
	Road             string
	At               *roads.LatLon
	AGS              string
	RadiusM          int
	FromExit, ToExit string
	Direction        string
}

// AroundPlace is the place the block is answered for: its name (the town of
// the junction nearest it, else that junction's name, else the chosen
// Gemeinde's), whether it was chosen (an ags key), and whether a position
// may lie outside Germany.
type AroundPlace struct {
	Name            string
	Picked, Outside bool
}

// AroundTown is a Gemeinde in the frame with its rank (pop, largest first:
// the count of towns after it, plus one; the population is never answered).
type AroundTown struct {
	Name string
	At   mapframe.Pt
	Rank int
}

// AroundContext is the map's context: the towns in the frame, the other
// motorways cut to it, and the frame's streets (nil: unread).
type AroundContext struct {
	Towns   []AroundTown
	Network []roads.NetworkRoad
	Streets []streets.Class
}

// MotorwayAroundAnswer is what lies around a position on a motorway.
type MotorwayAroundAnswer struct {
	Road     string
	Register roads.Register
	Place    AroundPlace
	At       roads.LatLon
	RadiusM  int
	Dir      string
	Around   roads.Around
	Account  roads.Account
	Other    *roads.NearRoad
	// Crossings are the road's interchanges inside the radius.
	Crossings []roads.Crossing
	Frame     streets.Frame
	Line      [][]roads.AroundLinePoint
	Context   *AroundContext
	VG250     []vg250.KindRuns
	ListMax   int
	Meta      Answer[struct{}]
	// LiveFailed is the road operator's read error when that read failed.
	LiveFailed error
}

// vg250Source is the register row of the VG250 border lines, held with the
// asset: the API credits it whenever a border line is drawn.
var vg250Source = access.Source{Family: vg250.Family, Domain: "places", Publisher: vg250.Publisher,
	AttributionText: vg250.Attribution, Licence: vg250.Licence, LicenceURL: vg250.LicenceURL, SourceURL: refTo(vg250.SourceURL)}

func refTo[T any](v T) *T { return &v }

// MotorwayAround answers what lies around a position on a motorway for key,
// as the platform's motorway page's "around you" block reads it
// (roads.MotorwayAroundOf): every row of the road operator, the parking
// sites and chargers the map may draw, the register's service areas and the
// DWD warnings on the road within the radius along the road and as the
// crow flies, the lamp over those ahead, the interchanges inside the radius,
// and the map. A road the register does not hold is roads.ErrUnknownRoad;
// a Gemeinde key none holds, or a road with no line to place on,
// places.ErrOutsideGermany. A key that may not read the location code list
// is refused (access.ErrNonePermitted).
func (s *Service) MotorwayAround(ctx context.Context, key access.Record, q AroundQuery) (MotorwayAroundAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, q.Road)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	if !gate.Permits(CorridorFamily) {
		return MotorwayAroundAnswer{}, access.ErrNonePermitted
	}
	out := MotorwayAroundAnswer{Road: r.Ref, RadiusM: q.RadiusM, ListMax: s.set.Around.ListMax}
	credited := []string{CorridorFamily}
	partial := false
	at, picked, placeName, err := s.aroundPlace(ctx, key, q)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	out.At = at
	live, now, fresh := gate.Permits(roads.MotorwayFamily), s.now(), s.set.MotorwaySummaryFresh
	read, err := s.repos.Motorways.MotorwayExit(ctx, r.Ref, now, fresh, live)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	out.Register, out.LiveFailed = read.Register, read.LiveFailed
	in := roads.AroundInput{Register: read.Register, At: at, RadiusM: float64(q.RadiusM), Now: now, Set: s.set.Around}
	in.Dir = roads.SenseOfCompass(read.Register.Junctions, q.Direction)
	out.Dir = q.Direction
	if q.FromExit != "" || q.ToExit != "" {
		if in.Chosen, err = chosenSpan(read.Register, q.FromExit, q.ToExit); err != nil {
			return MotorwayAroundAnswer{}, err
		}
	}
	liveRead := live && read.LiveFailed == nil && roads.ExitLiveOf(read.Live, now, fresh) == roads.ExitLiveRead
	if liveRead {
		in.Rows = roads.AroundEventRows(read.Register, read.Listing, read.Warnings)
		credited = append(credited, roads.MotorwayFamily)
	}
	partial = !liveRead
	chargers, chPartial, err := s.exitChargers(ctx, key, r.Ref)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	parkingSites, pPartial, err := s.exitParking(ctx, reg, gate, r.Ref, now)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	stops := slices.Concat(parkingSites, chargers)
	in.Rows = slices.Concat(in.Rows, roads.AroundStops(stops), roads.AroundServices(read.Register))
	warnFams, permitted, wPartial, err := s.aroundWarnings(ctx, reg, gate, r.Ref, &in)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	partial = partial || chPartial || pPartial || wPartial
	a, ok := roads.MotorwayAroundOf(in)
	if !ok {
		return MotorwayAroundAnswer{}, places.ErrOutsideGermany
	}
	out.Around = a
	for _, i := range a.Items {
		for _, st := range stops {
			if i.Row.ID != nil && *i.Row.ID == st.ID && !slices.Contains(credited, st.Family) {
				credited = append(credited, st.Family)
			}
		}
	}
	if slices.ContainsFunc(a.Items, func(i roads.AroundItem) bool { return i.Row.Kind == roads.AroundDWD }) {
		credited = append(credited, warnFams...)
	}
	out.Account = roads.AroundAccount(read.Register, a, in.Dir, aroundSight(liveRead, permitted))
	out.Place = AroundPlace{Name: placeName, Picked: picked}
	if !picked {
		facts, err := s.repos.MapLayers.PositionFacts(ctx, geo.Point{Lat: at.Lat, Lon: at.Lon})
		if err != nil {
			return MotorwayAroundAnswer{}, err
		}
		out.Place.Outside = !facts.InGermany()
		near := a.Near
		if near >= 0 {
			j := read.Register.Junctions[near]
			out.Place.Name = j.Name
			if j.Town != nil && j.Town.Name != "" {
				out.Place.Name = j.Town.Name
			}
		}
	}
	cs, cMeta, err := s.aroundCrossings(ctx, key, r.Ref, read.Register, a, at, float64(q.RadiusM))
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	out.Crossings = cs
	if len(cs) > 0 {
		credited = append(credited, familyNames(cMeta.Families)...)
	}
	radiusKm := float64(q.RadiusM) / 1000
	out.Frame = roads.AroundFrame(a, at, radiusKm)
	out.Line = roads.AroundLine(read.Register.Line, out.Frame, s.set.Around.LineMarginKm)
	lines, err := s.repos.MapLayers.MotorwayLines(ctx)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	if o, ok := roads.OtherRoad(lines, r.Ref, at); ok {
		out.Other = &o
	}
	ctxFams, err := s.aroundContext(ctx, key, &out, lines, a.Anchor.At)
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	credited = append(credited, ctxFams...)
	out.VG250 = []vg250.KindRuns{}
	if radiusKm < s.set.Around.VG250BelowKm {
		out.VG250 = vg250.Runs(roads.RectOf(out.Frame))
	}
	slices.Sort(credited)
	fams, err := s.attributed(ctx, slices.Compact(credited))
	if err != nil {
		return MotorwayAroundAnswer{}, err
	}
	if len(out.VG250) > 0 {
		fams = append(fams, provenance.Family{Source: vg250Source, NeverStale: true})
	}
	out.Meta = Answer[struct{}]{Families: fams, Partial: partial, At: now}
	return out, nil
}

// aroundPlace is the position the block is answered for: a cell as asked,
// or a chosen Gemeinde's point with its name (places.ErrOutsideGermany when
// no Gemeinde holds the key).
func (s *Service) aroundPlace(ctx context.Context, key access.Record, q AroundQuery) (roads.LatLon, bool, string, error) {
	if q.AGS == "" {
		return *q.At, false, "", nil
	}
	g, _, err := s.GemeindeByAGS(ctx, key, q.AGS)
	if errors.Is(err, places.ErrNotFound) || errors.Is(err, access.ErrNonePermitted) {
		return roads.LatLon{}, false, "", places.ErrOutsideGermany
	}
	if err != nil {
		return roads.LatLon{}, false, "", err
	}
	return roads.LatLon{Lat: g.Location.Lat, Lon: g.Location.Lon}, true, g.Name, nil
}

// chosenSpan is the stretch between two exits of the register by their
// ids, as a stretch's query names it (one alone: to the road's end it
// faces); roads.ErrUnknownExit when an id is no junction of it.
func chosenSpan(reg roads.Register, from, to string) (*roads.Span, error) {
	idx := func(id string, dflt int) (int, error) {
		if id == "" {
			return dflt, nil
		}
		i := slices.IndexFunc(reg.Junctions, func(j roads.RegisterJunction) bool { return "58:1:"+strconv.Itoa(j.Code) == id })
		if i < 0 {
			return 0, roads.ErrUnknownExit
		}
		return i, nil
	}
	lo, err := idx(from, len(reg.Junctions)-1)
	if err != nil {
		return nil, err
	}
	hi, err := idx(to, 0)
	if err != nil {
		return nil, err
	}
	if from == "" {
		lo = 0
	}
	if to == "" {
		hi = len(reg.Junctions) - 1
	}
	return &roads.Span{Lo: min(lo, hi), Hi: max(lo, hi)}, nil
}

// aroundWarnings reads the DWD warnings on the road (in force, or starting
// within the motorway look-ahead) of the weather families key may read into
// the input, and the road-weather families' answer; the families read, the
// ones permitted, and whether one was withheld.
func (s *Service) aroundWarnings(ctx context.Context, reg []access.Terms, gate access.Gate, road string, in *roads.AroundInput) ([]string, []string, bool, error) {
	permitted, partial, err := gate.Answer(access.Answering(reg, "weather"))
	if err != nil {
		return nil, nil, true, nil
	}
	rw, err := s.repos.Motorways.MotorwayWarnings(ctx, road, permitted, in.Now, in.Now.Add(s.set.MotorwayLookAhead), roads.MotorwayWarningsMax)
	if err != nil {
		return nil, nil, false, err
	}
	var fams []string
	ws := make([]roads.AroundDWDWarning, 0, len(rw.Warnings))
	for _, w := range rw.Warnings {
		fams = append(fams, w.Family)
		event := ""
		if w.Event != nil {
			event = *w.Event
		}
		from := w.From
		pts := make([]roads.LatLon, len(w.Points))
		for i, p := range w.Points {
			pts[i] = roads.LatLon{Lat: p.Lat, Lon: p.Lon}
		}
		ws = append(ws, roads.AroundDWDWarning{Event: event, Level: int(w.Level), From: &from, Points: pts})
	}
	in.Warnings = roads.AroundDWDRows(ws, in.Now)
	return fams, permitted, partial, nil
}

// aroundSight is the sight the block's lamp is judged with: the road
// operator's group, fresh when its live read answered, and the weather
// warnings' group, fresh when a weather family was read.
func aroundSight(liveRead bool, weather []string) []ampel.SightEntry {
	op, w := ampel.SightMissing, ampel.SightMissing
	if liveRead {
		op = ampel.SightFresh
	}
	if len(weather) > 0 {
		w = ampel.SightFresh
	}
	return []ampel.SightEntry{{Group: ampel.GroupOperator, State: op}, {Group: ampel.GroupWeather, State: w}}
}

// aroundCrossings are the road's interchanges whose junction lies inside
// the radius (along the road from the anchor and as the crow flies from the
// position), as MotorwayCrossings answers them.
func (s *Service) aroundCrossings(ctx context.Context, key access.Record, road string, reg roads.Register, a roads.Around, at roads.LatLon, r float64) ([]roads.Crossing, Answer[struct{}], error) {
	// The corridor is permitted here (MotorwayAround asked it first), so the
	// read refuses nothing.
	c, err := s.MotorwayCrossings(ctx, key, road)
	if err != nil {
		return nil, Answer[struct{}]{}, err
	}
	ch := roads.Chainages(reg.Line)
	out := []roads.Crossing{}
	for _, x := range c.Crossings {
		p := roads.LatLon{Lat: x.Junction.Lat, Lon: x.Junction.Lon}
		spot, ok := roads.SpotOn(reg.Line, ch, p)
		if !ok || abs(spot.Along-a.Anchor.Along) > r || geo.MetresBetween(geo.Point{Lat: at.Lat, Lon: at.Lon}, geo.Point{Lat: p.Lat, Lon: p.Lon}) > r {
			continue
		}
		out = append(out, x)
	}
	return out, c.Meta, nil
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// familyNames are the families' names.
func familyNames(fs []provenance.Family) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Source.Family
	}
	return out
}

// aroundContext reads the map's context into the answer: the towns in the
// frame (largest first, at most the setting) and the other motorways cut to
// it, and the frame's streets; the families it credits. A key that may read
// no town reads no context (nil); one that may read no street, no streets.
func (s *Service) aroundContext(ctx context.Context, key access.Record, out *MotorwayAroundAnswer, lines []roads.MapLine, anchor roads.LatLon) ([]string, error) {
	w, so, e, n := roads.TownBox(out.Frame, anchor)
	towns, err := s.MapTowns(ctx, key, places.MapTownsQuery{Box: &places.Box{West: w, South: so, East: e, North: n}, Limit: s.set.Around.TownsMax})
	if errors.Is(err, access.ErrNonePermitted) || errors.Is(err, access.ErrTermsNotAccepted) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := &AroundContext{Towns: []AroundTown{}, Network: roads.AroundNetwork(lines, out.Road, out.Frame)}
	var credited []string
	for _, t := range towns.Towns {
		q := roads.FramePt(roads.LatLon{Lat: t.At.Lat, Lon: t.At.Lon})
		if t.Name != "" && roads.InFrame(out.Frame, q) {
			c.Towns = append(c.Towns, AroundTown{Name: t.Name, At: q})
		}
	}
	for i := range c.Towns {
		c.Towns[i].Rank = len(c.Towns) - i
	}
	if len(c.Towns) > 0 {
		credited = append(credited, familyNames(towns.Meta.Families)...)
	}
	st, err := s.MapStreets(ctx, key, out.Frame)
	switch {
	case errors.Is(err, access.ErrNonePermitted) || errors.Is(err, access.ErrTermsNotAccepted):
	case err != nil:
		return nil, err
	default:
		c.Streets = st.Classes
		if len(st.Classes) > 0 {
			credited = append(credited, familyNames(st.Meta.Families)...)
		}
	}
	out.Context = c
	return credited, nil
}
