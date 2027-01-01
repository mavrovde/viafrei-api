package features

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Roads is the port to the road-conditions store.
type Roads interface {
	// MunicipalitiesNear returns, by the point, the municipality of each point:
	// the town of its nearest address, else the one whose centre is nearest,
	// within maxM metres of it, of the families; a point with none is absent.
	MunicipalitiesNear(ctx context.Context, at []geo.Point, maxM float64, families []string) (map[geo.Point]roads.NearMunicipality, error)
	// Road returns the road with a canonical reference, or
	// roads.ErrUnknownRoad.
	Road(ctx context.Context, ref string) (roads.Road, error)
	// Motorway reads a motorway as the platform's motorway tool does; a
	// road with no recent sweep answers a zero Tick.
	Motorway(ctx context.Context, q roads.MotorwayQuery) (roads.MotorwayRead, error)
	// RoadStatus reads q as the platform's road status by road number does.
	RoadStatus(ctx context.Context, q roads.RoadStatusQuery) (roads.RoadStatusRead, error)
	// SituationsOnRoad returns, from one snapshot, up to q.Limit active
	// situations on the road of the roads families, in the platform's
	// motorway status order, and whether there are more; the lamp's view of
	// every situation in the scope (the road and direction, whatever the
	// filters keep); the weather warnings of the weather families in force
	// in an area the road crosses (none read when no weather family is
	// given); the freshness of every family given; the states of the road's
	// junctions, the roads families given that cover their traffic messages,
	// and the newest confirmation of those and of the weather families.
	SituationsOnRoad(ctx context.Context, q roads.CorridorQuery, fams roads.Families, now time.Time) (roads.Page, error)
	// SituationsNear is SituationsOnRoad for the radius of a position, by
	// severity then distance; the warnings are those of an area within the
	// radius, and the states those of the junctions within it, else of the
	// junction nearest the position.
	SituationsNear(ctx context.Context, q roads.AreaQuery, fams roads.Families, now time.Time) (roads.Page, error)
	// Situation returns one situation of the given families that is active
	// or ended after endedSince, or roads.ErrUnknownSituation.
	Situation(ctx context.Context, id string, families []string, endedSince time.Time) (roads.Situation, error)
	// Situations returns, in one read, those of ids that Situation would:
	// an id unknown, of another family or ended before endedSince is absent.
	Situations(ctx context.Context, ids []string, families []string, endedSince time.Time) ([]roads.Situation, error)
}

// Conditions is the answer about the situations of a road or an area: the
// page of situations and the lamp over every situation that answers.
type Conditions struct {
	Answer[roads.Situation]
	// Road is the road asked about; nil for an area.
	Road   *roads.Road
	Lamp   roads.Lamp
	Reason *roads.Reason
	// Reasons are every reason of the lamp with its count, Sight the sight
	// of every group the lamp read (roads.Account).
	Reasons []roads.ReasonCount
	Sight   []ampel.SightEntry
	// Covering are, for a road the register does not hold, the roads
	// families read that hold a situation on a road of its class; nil for a
	// registered road or an area.
	Covering []string
	// Counts are, by family, how many situations the filters keep, before
	// the limit (roads.Page.Counts).
	Counts map[string]int
	// Elsewhere are, for a Land, the situations kept on its roads outside
	// it, by road (roads.Page.Elsewhere).
	Elsewhere map[string]int
	// Motorways are, for a Land, its motorways' Autobahn GmbH situations
	// in force by kind (roads.Page.Motorways).
	Motorways []roads.MotorwayCount
	// Stamps are the Stand of every attributed family that has one
	// (roads.Stamps), as the platform's road status states each source's.
	Stamps []roads.Stamp
	// Read are every family the lamp read, whether or not it contributed
	// (Families names only those): a new version of any of them, or of its
	// confirmation, may change the lamp.
	Read roads.Families
	// Motorway is a registered motorway's answer as the platform's motorway
	// tool gives it; nil for any other road, an area, a window ahead or a
	// key that may not read the road operator's events.
	Motorway *roads.MotorwayAnswer
	// Police are the police and Land messages the lamp read, by kind
	// (roads.PoliceCountsOf): over the lamp's scope, whatever the list's
	// filters, limit and cursor keep.
	Police roads.PoliceCounts
	// RoadStatus is the road's status as the platform's road status by road
	// number gives it; nil for an area or a key that may read none of its
	// sources.
	RoadStatus *roads.RoadStatusAnswer
	// Missing are the roads sources the key may read that the answer may
	// lack: how they are answered is lost from the database
	// (answers.Set.Unplaced). The lamp's sight is then limited.
	Missing []string
}

// missingOf are the sources of permitted that the answer read as answer says
// may lack (answers.Set.Unplaced).
func missingOf(answer string, permitted []string) []string {
	return slices.DeleteFunc(answers.Current().Unplaced(answer), func(f string) bool { return !slices.Contains(permitted, f) })
}

// sights are the sight of every group the lamp reads (ampelOf's sight):
// one entry per permitted roads family (missing without a freshness row or
// data, stale past its threshold); one missing entry when a roads family
// the key may not read was left out (partial); the weather warnings' sight,
// fresh only when the read answered (every weather family permitted and
// read) and, for each weather family, a warning is held or the family is
// current by its newest confirmation, missing otherwise; and the traffic
// messages' sight of every state in scope, judged over the roads families
// read that cover it (one missing entry when no state is in scope).
func sights(p roads.Page, fams roads.Families, partial, weatherRead bool, now time.Time) []ampel.SightEntry {
	fresh := map[string]ampel.Sight{}
	for _, f := range p.Sources {
		fresh[f.Source.Family] = roads.SourceSight(f.Assess(now))
	}
	var out []ampel.SightEntry
	for _, f := range fams.Roads {
		s, ok := fresh[f]
		if !ok {
			s = ampel.SightMissing
		}
		out = append(out, ampel.SightEntry{Group: roads.GroupRoads, State: s, Family: f})
	}
	if partial || len(missingOf(answers.ReadRoadStatus, fams.Roads)) > 0 {
		out = append(out, ampel.SightEntry{Group: roads.GroupRoads, State: ampel.SightMissing})
	}
	weather := ampel.SightMissing
	if len(fams.Weather) > 0 {
		weather = ampel.SightFresh
	}
	for _, f := range fams.Weather {
		var c *ampel.Confirmation
		if v, ok := p.Confirmations[f]; ok {
			c = &v
		}
		if s := ampel.WarningSightOf(weatherRead, len(p.Warnings), c, now); s != ampel.SightFresh {
			weather = s
		}
	}
	out = append(out, ampel.SightEntry{Group: ampel.GroupWeather, State: weather})
	return append(out, ampel.MessageSight(p.States, p.Coverage, p.Confirmations, now)...)
}

// conditions reads a page of situations of the permitted roads families and
// the weather warnings of the permitted weather families in one snapshot,
// post-checks and attributes it, and computes the lamp over every situation
// and warning in the scope with the sight of every group read.
//
// Every question reads the same families, whatever its window: one over the
// days ahead holds what is in force now and what begins in it. A family left
// out for the question's date hid the closures in force from everyone who
// asked about tomorrow.
//
// place and point are the place asked about, "" and nil for a road or a Land: a
// source that says something of its data there is credited with it whether or
// not a row of it is listed (statedAt).
func (s *Service) conditions(ctx context.Context, key access.Record, place string, point *geo.Point, read func(fams roads.Families, now time.Time) (roads.Page, error)) (Conditions, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Conditions{}, err
	}
	fams, partial, weatherRead, err := roadFamilies(reg, gate)
	if err != nil {
		return Conditions{}, err
	}
	permitted, weather := fams.Roads, fams.Weather
	now := s.now()
	p, err := read(fams, now)
	if err != nil {
		return Conditions{}, err
	}
	s.countUnlisted(ctx, p.Items)
	registers, err := s.placed(ctx, reg, gate, p.Items)
	if err != nil {
		return Conditions{}, err
	}
	contributed := make([]string, 0, len(p.Items)+len(p.Warnings))
	for _, v := range p.Items {
		contributed = append(contributed, v.Family)
	}
	for _, w := range p.Warnings {
		contributed = append(contributed, w.Family)
	}
	// The other publishers of a situation listed once are credited with it.
	var also []string
	for _, v := range p.Items {
		also = append(also, v.AlsoFrom...)
	}
	if err := gate.Check(append(slices.Clone(contributed), also...)); err != nil {
		return Conditions{}, err
	}
	// The attribution: the families that contributed a situation, or every
	// permitted roads family when none did (a warning found is no
	// situation: the roads answer is still the roads families' "nothing
	// here"); the families of the warnings found; and every weather family
	// the lamp read, whose warnings (or their absence) the lamp states, as
	// the platform credits the DWD on every road status.
	consulted := slices.Clone(contributed[:len(p.Items)])
	using := slices.Clone(contributed)
	if len(consulted) == 0 {
		if consulted, err = s.consultedIn(ctx, provenance.DatasetRoadEvents, permitted); err != nil {
			return Conditions{}, err
		}
	}
	consulted = append(consulted, contributed[len(p.Items):]...)
	for i := range p.Items {
		also = append(also, publishers(p.Items[i].Origins())...)
	}
	stated, err := s.statedAt(ctx, reg, point, p.States, permitted)
	if err != nil {
		return Conditions{}, err
	}
	also = append(also, stated...)
	consulted, using = append(consulted, also...), append(using, also...)
	// The weather families whose warnings the lamp reads, not those of road
	// weather (a road-weather station's note and credit belong to an
	// answer that states its readings).
	warned, err := s.consultedIn(ctx, provenance.DatasetWarnings, weather)
	if err != nil {
		return Conditions{}, err
	}
	consulted = append(consulted, warned...)
	// A Land's answer credits the families that placed its situations in
	// the Land, as the platform's Land form credits BKG.
	consulted = append(consulted, p.Placed...)
	consulted = append(consulted, registers...)
	slices.Sort(consulted)
	consulted = slices.Compact(consulted)
	// A kept page's provenance may come from a kept read too (#402): the
	// same families on every request of the page.
	// The families of a place's are its own, and more than a keeper could hold.
	pctx := ctx
	if !p.ReadAt.IsZero() && point == nil {
		pctx = provenance.WithKept(ctx)
	}
	attributed, err := s.attributedUsing(pctx, consulted, using)
	if err != nil {
		return Conditions{}, err
	}
	acc := roads.AccountOf(p.Messages, warningLevels(p), sights(p, fams, partial, weatherRead, now))
	// A kept page (#365) is answered as of its own read, not the request,
	// and never newer than its provenance's kept read (#402).
	at := now
	if !p.ReadAt.IsZero() {
		at = oldestRead(p.ReadAt, provenance.KeptReadAt(pctx))
	}
	s.translateSituations(ctx, p.Items, place)
	wordHeadlines(ctx, attributed, p.Items)
	creditTranslated(attributed, p.Items)
	return Conditions{
		Answer: Answer[roads.Situation]{Items: p.Items, HasMore: p.HasMore, Families: attributed, Partial: partial, At: at,
			ChangesAt: p.ChangesAt(at)},
		Lamp: acc.Lamp, Reason: acc.Reason, Reasons: acc.Reasons, Sight: acc.Sight, Read: fams, Covering: p.Covering,
		Counts: p.Counts, Elsewhere: p.Elsewhere, Motorways: p.Motorways, Stamps: roads.Stamps(attributed, p.Confirmations), Police: roads.PoliceCountsOf(p.Messages),
		Missing: missingOf(answers.ReadRoadStatus, permitted),
	}, nil
}

// countUnlisted logs how many names of the parties to the listed works are
// not on the reviewed list (roads.WorksParties), and so are not answered:
// their number alone, never a name.
func (s *Service) countUnlisted(ctx context.Context, items []roads.Situation) {
	n := 0
	for _, v := range items {
		n += v.WorksUnlisted
	}
	if n > 0 {
		s.log.InfoContext(ctx, "names of parties to city works not on the reviewed list: not answered", "kind", "works_names_unlisted", "count", n)
	}
}

// roadFamilies are the families a roads answer reads for key's gate: the
// roads families it may read and whether some were left out (partial), and the weather families its lamp
// reads. The weather warnings are public: the lamp reads every weather family
// the key may read, whether or not its plan holds the weather scope, as the
// platform's road status reads the DWD warnings for every asker. A key that
// may read no weather family reads no warning: the weather group is then
// missing, never an error of the roads question.
func roadFamilies(reg []access.Terms, gate access.Gate) (fams roads.Families, partial, weatherRead bool, err error) {
	permitted, partial, err := gate.Answer(access.Answering(reg, "roads"))
	if err != nil {
		return roads.Families{}, false, false, err
	}
	w, wpartial, werr := gate.Answer(access.Answering(reg, "weather"))
	return roads.Families{Roads: permitted, Weather: w}, partial, werr == nil && !wpartial, nil
}

// warningLevels are the levels of the page's weather warnings.
func warningLevels(p roads.Page) []int {
	levels := make([]int, len(p.Warnings))
	for i, w := range p.Warnings {
		levels[i] = w.Level
	}
	return levels
}

// MotorwayConditions answers "what is happening on this road" for key
// (FR-ROAD-003, FR-ROAD-004). The road is resolved first. A motorway the
// register does not hold is unknown (roads.ErrUnknownRoad), as the
// platform's roadworks-ahead answer refuses it (G6), unless q.AnyMotorway
// (a watch) reads it as any other unheld road. q.SituationsOnly (a watch)
// reads no motorway answer and no road status. Any other road it does
// not hold (a federal, Land or city road) is answered as that answer answers
// it: from the situations whose reference names it, with the families that
// hold any situation on a road of its class (Covering), and crediting only
// the families that contributed one, so an empty list credits none.
func (s *Service) MotorwayConditions(ctx context.Context, key access.Record, q roads.CorridorQuery) (Conditions, error) {
	road, err := s.repos.Roads.Road(ctx, q.Road)
	if errors.Is(err, roads.ErrUnknownRoad) && (q.AnyMotorway || roads.ClassOf(q.Road) != roads.ClassMotorway) {
		road, err = roads.Road{Ref: q.Road, Class: roads.ClassOf(q.Road), States: []string{}}, nil
		q.Unregistered, q.Class = true, road.Class
	}
	if err != nil {
		return Conditions{}, err
	}
	q.Road = road.Ref
	c, err := s.conditions(ctx, key, "", nil, func(fams roads.Families, now time.Time) (roads.Page, error) {
		return s.repos.Roads.SituationsOnRoad(ctx, q, fams, now)
	})
	if err != nil {
		return Conditions{}, err
	}
	c.Road = &road
	if q.SituationsOnly {
		return unregistered(c, q), nil
	}
	more, err := s.motorway(ctx, &c, q)
	if err != nil {
		return Conditions{}, err
	}
	answered, err := s.roadStatus(ctx, key, &c, q)
	if err != nil {
		return Conditions{}, err
	}
	// The motorway answer and the road status credit their families beside
	// the situations' in one read of the register (#318): each read of it
	// takes tens of milliseconds of the request's one budget.
	if c.Motorway != nil || c.RoadStatus != nil {
		names := make([]string, 0, len(c.Families)+len(more)+len(answered))
		for _, f := range c.Families {
			names = append(names, f.Source.Family)
		}
		names = append(append(names, more...), answered...)
		slices.Sort(names)
		if c.Families, err = s.attributedUsing(ctx, slices.Compact(names), append(more, listedOn(c)...)); err != nil {
			return Conditions{}, err
		}
		creditChanges(c.Families, c.Items)
	}
	if c.RoadStatus != nil {
		s.translateTexts(ctx, c.Families, roadStatusTexts(ctx, c.RoadStatus))
	}
	return unregistered(c, q), nil
}

// listedOn are the families of the rows a road's answer gives, the authors a
// relay names among them: those its situations were attributed as using
// (they carry their statement) and those of the road status's rows, which
// names the sources it asked beside them.
func listedOn(c Conditions) []string {
	var out []string
	for i := range c.Families {
		if len(provenance.Notes(c.Families[i:i+1], provenance.Statement)) > 0 {
			out = append(out, c.Families[i].Source.Family)
		}
	}
	if c.RoadStatus != nil {
		for _, v := range c.RoadStatus.Items {
			out = append(append(out, v.Family), publishers(v.Origins)...)
		}
		for _, v := range c.RoadStatus.Strategies {
			out = append(append(out, v.Family), publishers(v.Origins)...)
		}
	}
	return out
}

// unregistered completes the answer of a road the register does not hold:
// the families covering its class, and none credited when it lists none.
func unregistered(c Conditions, q roads.CorridorQuery) Conditions {
	if q.Unregistered {
		if c.Covering == nil {
			c.Covering = []string{}
		}
		if len(c.Items) == 0 {
			c.Families = nil
		}
	}
	return c
}

// motorway adds the platform's motorway answer to c: a registered
// motorway, asked now, by a key that may read the road operator's events,
// with a sweep in the last half hour. It answers the families the answer
// credits beside the situations' (MotorwayConditions attributes them).
func (s *Service) motorway(ctx context.Context, c *Conditions, q roads.CorridorQuery) ([]string, error) {
	if q.Unregistered || q.Ahead || c.Road.Class != roads.ClassMotorway {
		return nil, nil
	}
	mq, ok := roads.MotorwayQueryOf(c.Road.Ref, q.Limit, c.At, c.Read.Roads)
	if !ok {
		return nil, nil
	}
	read, err := s.repos.Roads.Motorway(ctx, mq)
	if err != nil || read.Tick.IsZero() {
		return nil, err
	}
	reasons := 0
	for _, r := range c.Reasons {
		reasons += r.Count
	}
	m := roads.MotorwayAnswerOf(read, reasons, c.At)
	s.motorwayWithoutCodes(&m)
	c.Motorway = &m
	return append([]string{roads.MotorwayFamily}, m.Families...), nil
}

// roadStatus adds the platform's road status by road number to c: its
// counts, its entries up to the limit, the sources that answered with their
// stamps and, on a motorway, the switched strategies; over the window asked,
// else the tool's three days. It answers the families that answered
// (MotorwayConditions attributes them).
func (s *Service) roadStatus(ctx context.Context, key access.Record, c *Conditions, q roads.CorridorQuery) ([]string, error) {
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return nil, err
	}
	permitted := slices.DeleteFunc(append(slices.Clone(roads.RoadStatusFamilies()), roads.StrategyFamilies()...), func(f string) bool { return !gate.Permits(f) })
	until := time.Time{}
	if q.Ahead {
		until = q.Until
	}
	rq, ok := roads.RoadStatusQueryOf(c.Road.Ref, c.Road.Class, q.Limit, c.At, until, permitted)
	if !ok {
		return nil, nil
	}
	read, err := s.repos.Roads.RoadStatus(ctx, rq)
	if err != nil {
		return nil, err
	}
	a := roads.RoadStatusAnswerOf(rq, read)
	s.roadStatusWithoutCodes(&a)
	answered := make([]string, 0, len(a.Answered)+len(a.Strategies))
	for _, f := range a.Answered {
		answered = append(answered, f.Family)
	}
	for _, st := range a.Strategies {
		answered = append(answered, st.Family)
	}
	if err := gate.Check(answered); err != nil {
		return nil, err
	}
	c.RoadStatus = &a
	for _, v := range a.Items {
		answered = append(answered, publishers(v.Origins)...)
	}
	for _, st := range a.Strategies {
		answered = append(answered, publishers(st.Origins)...)
	}
	return answered, nil
}

// RoadConditions answers "what is happening on the roads near here" for key
// (FR-ROAD-006), with the lamp over every situation in the scope and every
// weather warning in force there, as a Land's answer (q.State) has it.
func (s *Service) RoadConditions(ctx context.Context, key access.Record, q roads.AreaQuery) (Conditions, error) {
	at := &q.At
	if q.State != "" {
		at = nil
	}
	return s.conditions(ctx, key, q.Place, at, func(fams roads.Families, now time.Time) (roads.Page, error) {
		if q.State != "" || q.Ahead {
			fams.MotorwayPlans = MotorwayPlanning(answers.Current())
		}
		return s.repos.Roads.SituationsNear(ctx, q, fams, now)
	})
}

// RoadSituation answers "what is this situation" for key: one situation of
// a permitted roads family, active or ended less than
// Settings.EndedRetention ago; one ended longer ago is not found.
func (s *Service) RoadSituation(ctx context.Context, key access.Record, id string) (Answer[roads.Situation], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Answer[roads.Situation]{}, err
	}
	// One situation is either answered or not found: a family the key may
	// not read makes it unknown, never a partial answer.
	permitted, _, err := gate.Answer(access.Answering(reg, "roads"))
	if err != nil {
		return Answer[roads.Situation]{}, err
	}
	now := s.now()
	sit, err := s.repos.Roads.Situation(ctx, id, permitted, now.Add(-s.set.EndedRetention))
	if err != nil {
		return Answer[roads.Situation]{}, err
	}
	if err := gate.Check([]string{sit.Family}); err != nil {
		return Answer[roads.Situation]{}, err
	}
	items := []roads.Situation{sit}
	s.translateSituations(ctx, items, "")
	registers, err := s.placed(ctx, reg, gate, items)
	if err != nil {
		return Answer[roads.Situation]{}, err
	}
	credited := append(publishers(sit.Origins()), sit.Family)
	fams, err := s.attributed(ctx, append(credited, registers...))
	if err != nil {
		return Answer[roads.Situation]{}, err
	}
	wordHeadlines(ctx, fams, items)
	creditTranslated(fams, items)
	out := Answer[roads.Situation]{Items: items, Families: fams, At: now}
	// An ended situation is answered until it leaves the retention.
	if sit.Until != nil {
		gone := sit.Until.Add(s.set.EndedRetention)
		out.ChangesAt = &gone
	}
	return out, nil
}

// placed is placedFor, and names the municipality of each of items that lies
// on no stretch between junctions (roads.NearMunicipality), for the first
// roads.municipality_reads of their points: many a roadwork is published with a
// road and a point alone. It returns the families that then say where one lies,
// the addresses among them where one named the town.
func (s *Service) placed(ctx context.Context, reg []access.Terms, gate access.Gate, items []roads.Situation) ([]string, error) {
	out := placedFor(gate, items)
	at := roads.Unplaced(items, s.set.MunicipalityReads)
	permitted, _, err := gate.Answer(access.Answering(reg, "places"))
	if len(at) == 0 || err != nil || !slices.Contains(permitted, gazetteerFamily) {
		return out, nil
	}
	near, err := s.repos.Roads.MunicipalitiesNear(ctx, at, s.set.MunicipalityNearM, permitted)
	if err != nil {
		return nil, err
	}
	if addresses, some := roads.SetNear(items, near); some {
		out = appendNew(appendNew(out, gazetteerFamily), addresses...)
	}
	return out, nil
}

// placedFor keeps in items what gate may read of where each situation lies
// on its motorway's junction register: no junction for a key that may not
// read the location-code points (CorridorFamily), no town for one that may
// not read the municipalities (gazetteerFamily). It returns the families
// that then name a junction or a town, to be credited, as the platform's
// motorway page credits the BASt location code list and the BKG.
func placedFor(gate access.Gate, items []roads.Situation) []string {
	var out []string
	for i := range items {
		p := &items[i].Place
		if !gate.Permits(CorridorFamily) {
			*p = roads.Placement{}
		}
		if !gate.Permits(gazetteerFamily) {
			p.Town = nil
		}
		if p.Placed() && !slices.Contains(out, CorridorFamily) {
			out = append(out, CorridorFamily)
		}
		if p.Town != nil && !slices.Contains(out, gazetteerFamily) {
			out = append(out, gazetteerFamily)
		}
	}
	return out
}
