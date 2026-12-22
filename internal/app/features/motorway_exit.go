package features

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// ExitParkingReachM is how far from a junction, as the crow flies, the
// exit's answer reads parking sites. A next stop lies within
// roads.ExitNextM of the junction on a sphere (roads.ExitWaysOf); the read
// measures on the spheroid, which differs by under one percent, and bounds
// the road's points CorridorM further out than the sites. The margin is the
// larger of roads.ExitAroundM and parking.CorridorM, so a site at the
// corridor's edge is read whichever of the two is changed.
const ExitParkingReachM = roads.ExitNextM + max(roads.ExitAroundM, parking.CorridorM)

// ExitParkingMax is how many parking sites a motorway's page reads along
// it, as the platform's CORRIDOR_PARKING_MAX.
const ExitParkingMax = 600

// exitParkingKind is the stored kind of the parking sites a motorway's map
// draws and an exit's next stop is one of: a lorry park or rest area, as
// every site of the platform's MAP_PARKING_SOURCES is. Which families'
// sites those are is read from the register (exitParking), never listed
// here: a list of family names went stale when the families were renamed,
// and the lorry parks of every family but the road operator's were lost.
const exitParkingKind = "truck"

var (
	// mapLicence are the licences whose rows a map may draw (MAP_LICENCE).
	mapLicence = regexp.MustCompile(`^(CC0 1\.0|CC BY 4\.0|CC BY 3\.0 DE|CC BY|dl-de/by-2-0|dl-de/zero-2-0|GeoNutzV|open data \(Autobahn GmbH\))$`)
	// mapUnready are the family ids a map never draws: one not yet open.
	mapUnready = regexp.MustCompile(`(?i)pending|planned`)
)

// mapDrawable reports whether a map may draw a row of the family whose
// source is src (mapDrawable): a licence of mapLicence with an attribution,
// never a planned family.
func mapDrawable(family string, src access.Source) bool {
	return src.AttributionText != "" && mapLicence.MatchString(src.Licence) && !mapUnready.MatchString(family)
}

// MotorwayExitAnswer is an exit's both directions.
type MotorwayExitAnswer struct {
	Road string
	// Register is the road's register the answer places by; Exit the
	// junction's index in it.
	Register roads.Register
	Exit     int
	Ways     roads.ExitWays
	// Interchange is the interchange or triangle the exit is, with every
	// motorway's point of it (roads.InterchangeOf); nil for any other.
	Interchange *roads.Interchange
	Meta        Answer[struct{}]
	// LiveFailed is the road operator's read error when that read failed:
	// the answer reads its lists as unread, as the platform's page does,
	// and the caller logs it.
	LiveFailed error
	// Whereabouts is the description of the junction's point as
	// PageLocation answers it; nil for a key that may not read it, when it
	// names nothing to read, or when its read failed. Its families are
	// among Meta's.
	Whereabouts *LocationAnswer
	// WhereaboutsFailed is why the description was not read: the answer
	// stands without it, and the caller logs it and answers partial.
	WhereaboutsFailed error
}

// MotorwayExit answers an exit's both directions for key as the platform's
// exit page shows them first (roads.ExitWaysOf): per carriageway the road
// operator's events within roads.ExitAroundM of the junction and the next
// stop within roads.ExitNextM, a Tank- und Rastanlage of the location code
// list, a parking site or a charger the map may draw. A key that may not
// read the road operator reads its lists as unread, and the answer is
// partial; a failed read of them reads them as unread too, the error in
// LiveFailed. One that may not read the location code list is refused
// (access.ErrNonePermitted). A road the register does not hold is
// roads.ErrUnknownRoad; a junction it does not hold roads.ErrUnknownExit.
func (s *Service) MotorwayExit(ctx context.Context, key access.Record, road, exitID string) (MotorwayExitAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return MotorwayExitAnswer{}, err
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return MotorwayExitAnswer{}, err
	}
	if !gate.Permits(CorridorFamily) {
		return MotorwayExitAnswer{}, access.ErrNonePermitted
	}
	live, now, fresh := gate.Permits(roads.MotorwayFamily), s.now(), s.set.MotorwaySummaryFresh
	// The road's own read decides first: it is the cheapest of the answer's
	// reads (on prod under a millisecond of storage), an unknown junction
	// pays for no other, and its junction is where the others look from.
	read, err := s.repos.Motorways.MotorwayExit(ctx, r.Ref, now, fresh, live)
	if err != nil {
		return MotorwayExitAnswer{}, err
	}
	exit := slices.IndexFunc(read.Register.Junctions, func(j roads.RegisterJunction) bool { return "58:1:"+strconv.Itoa(j.Code) == exitID })
	if exit < 0 {
		return MotorwayExitAnswer{}, roads.ErrUnknownExit
	}
	at := read.Register.Junctions[exit]
	// The chargers along the road, the parking along it and the description
	// of the junction's point ask nothing of each other, so they are read
	// together, at most Settings.ReadsAtOnce at once (each read takes one
	// admission permit): one after the other they were the answer's time. A
	// part that waits for its turn stops waiting when the request ends; a
	// part whose request has ended reads nothing and answers the request's
	// error. Their failures are judged in the order they were read in
	// before, so the answer's error is the same.
	var (
		chargeErr, parkErr      error
		chargers, parks         []roads.ExitStop
		partial, parkingPartial bool
		where                   *LocationAnswer
		whereNamed              []string
		whereErr                error
	)
	var slots chan struct{}
	if n := s.set.ReadsAtOnce; n > 0 {
		slots = make(chan struct{}, n)
	}
	var wg sync.WaitGroup
	parts := partPanics{log: s.log, answer: "motorway_exit"}
	part := func(name string, failed *error, fn func()) {
		parts.do(&wg, name, func() {
			if slots != nil {
				select {
				case slots <- struct{}{}:
					defer func() { <-slots }()
				case <-ctx.Done():
				}
			}
			if err := ctx.Err(); err != nil {
				*failed = err
				return
			}
			fn()
		})
	}
	part("charging", &chargeErr, func() { chargers, partial, chargeErr = s.exitChargers(ctx, key, r.Ref) })
	part("parking", &parkErr, func() {
		parks, parkingPartial, parkErr = s.exitParking(ctx, reg, gate, r.Ref, geo.Point{Lat: at.Lat, Lon: at.Lon}, ExitParkingReachM, now)
	})
	part("whereabouts", &whereErr, func() {
		where, whereNamed, whereErr = s.pageLocated(ctx, key, geo.Point{Lat: at.Lat, Lon: at.Lon})
	})
	wg.Wait()
	parts.raise()
	if chargeErr != nil {
		return MotorwayExitAnswer{}, chargeErr
	}
	if parkErr != nil {
		return MotorwayExitAnswer{}, parkErr
	}
	in := roads.ExitInput{Register: read.Register, Exit: exit, Live: roads.ExitLiveUnread}
	if live && read.LiveFailed == nil {
		in.Live = roads.ExitLiveOf(read.Live, now, fresh)
	}
	if in.Live == roads.ExitLiveRead {
		in.Events = roads.ExitEventsOf(read.Register, read.Listing, read.Warnings)
	}
	in.Charging, in.Parking = chargers, parks
	ways, ok := roads.ExitWaysOf(in)
	if !ok {
		return MotorwayExitAnswer{}, roads.ErrUnknownExit
	}
	var ix *roads.Interchange
	if j := read.Register.Junctions[exit]; roads.IsInterchange(j) {
		points, err := s.repos.Motorways.MotorwayInterchange(ctx, r.Ref, j.Code)
		if err != nil {
			return MotorwayExitAnswer{}, err
		}
		ix = roads.InterchangeOf(r.Ref, j, points)
	}
	credited := []string{CorridorFamily}
	if in.Live != roads.ExitLiveUnread {
		credited = append(credited, roads.MotorwayFamily)
	}
	for _, n := range []*roads.ExitWayStop{ways.Pos.Next, ways.Neg.Next} {
		if n != nil && !slices.Contains(credited, n.Family) {
			credited = append(credited, n.Family)
		}
	}
	slices.Sort(credited)
	fams, err := s.attributed(ctx, credited)
	if err != nil {
		return MotorwayExitAnswer{}, err
	}
	// The description's families are credited beside the answer's own, as
	// PageLocation credits a page's; a failure of the description or of its
	// credits leaves it out and the answer standing.
	if whereErr == nil && where != nil {
		var with []provenance.Family
		if with, whereErr = s.withCredits(ctx, fams, whereNamed); whereErr == nil {
			fams = with
		}
	}
	if whereErr != nil {
		where = nil
	}
	return MotorwayExitAnswer{Road: r.Ref, Register: read.Register, Exit: exit, Ways: ways, Interchange: ix, LiveFailed: read.LiveFailed,
		Whereabouts: where, WhereaboutsFailed: whereErr,
		Meta: Answer[struct{}]{Families: fams, Partial: partial || parkingPartial || !live, At: now}}, nil
}

// exitChargers are the chargers along the road the map may draw, as the
// motorway page lists them (MotorwayCharging), with whether a family that
// could answer was withheld; none, and partial, when the key may read no
// charging family.
func (s *Service) exitChargers(ctx context.Context, key access.Record, road string) ([]roads.ExitStop, bool, error) {
	a, err := s.MotorwayCharging(ctx, key, road, energy.HeldFilter{})
	if errors.Is(err, access.ErrNonePermitted) || errors.Is(err, access.ErrTermsNotAccepted) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	src := map[string]access.Source{}
	for _, f := range a.Meta.Families {
		src[f.Source.Family] = f.Source
	}
	var out []roads.ExitStop
	for _, v := range a.Sites {
		r := v.Record
		if !mapDrawable(r.Source, src[r.Source]) {
			continue
		}
		out = append(out, roads.ExitStop{Kind: roads.StopCharging, ID: r.SiteID, Name: r.Name, Operator: r.Operator, Family: r.Source,
			At: roads.LatLon{Lat: r.Location.Lat, Lon: r.Location.Lon}, MaxPowerKw: v.MaxPowerKw})
	}
	return out, a.Meta.Partial, nil
}

// exitParking are the parking sites along the road of the sources the map
// may draw, as the motorway page reads them (the parking corridor of the
// families key may read, the nearest ExitParkingMax, the drawable kept), with
// whether a family that could answer was withheld; none, and partial, when
// the key may read no parking family (or only ones whose terms wait).
//
// The read is asked for what its answers can use, not for the road's whole
// list: the sites alone (no occupancy, no report time) of exitParkingKind,
// of the families the key may read that a map may draw by the register's
// licence and attribution of each (mapDrawable, as the chargers') and, with
// a reachM, only those within it of at (0 = the whole road's).
func (s *Service) exitParking(ctx context.Context, reg []access.Terms, gate access.Gate, road string, at geo.Point, reachM int, now time.Time) ([]roads.ExitStop, bool, error) {
	permitted, partial, err := gate.Answer(access.Answering(reg, "parking"))
	if err != nil {
		return nil, true, nil
	}
	if len(permitted) == 0 {
		return nil, partial, nil
	}
	sources, err := s.repos.Register.Provenance(ctx, permitted, s.lang(ctx))
	if err != nil {
		return nil, false, err
	}
	var drawable []string
	for _, f := range sources {
		if mapDrawable(f.Source.Family, f.Source) {
			drawable = append(drawable, f.Source.Family)
		}
	}
	if len(drawable) == 0 {
		return nil, partial, nil
	}
	sites, _, _, err := s.repos.Parking.ParkingNear(ctx, parking.Query{Road: road, Nearest: true, SitesOnly: true, Limit: ExitParkingMax,
		Kind: exitParkingKind, At: at, RadiusM: reachM}, drawable, drawable, now)
	if err != nil {
		return nil, false, err
	}
	var out []roads.ExitStop
	for _, v := range sites {
		if slices.Contains(drawable, v.Family) && v.StoredKind == exitParkingKind {
			out = append(out, roads.ExitStop{Kind: roads.StopParking, ID: v.ID, Name: v.Name, Family: v.Family,
				At: roads.LatLon{Lat: v.Location.Lat, Lon: v.Location.Lon}})
		}
	}
	return out, partial, nil
}
