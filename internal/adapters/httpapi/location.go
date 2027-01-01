package httpapi

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

// LocationInput is the input of describeLocation.
type LocationInput struct {
	AtPosition
	Include []string `query:"include" enum:"border_crossings" doc:"border_crossings: for a position that may lie outside Germany, also the motorway border crossings near it (data.borderCrossings). Without it, or for a position in Germany, the answer is unchanged."`
}

// LocationAddress is the nearest address to a position.
type LocationAddress struct {
	Address
	DistanceM int `json:"distanceM" doc:"Distance from the asked position in metres."`
}

// LocationPlace is a place a position lies in or near.
type LocationPlace struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Code         *string  `json:"code" nullable:"true" doc:"The official region code; null when none."`
	Location     Position `json:"location"`
	DistanceM    *int     `json:"distanceM" nullable:"true" doc:"Distance from the asked position in metres, to 100 m (under 50 m to the metre); null for the Land of a district."`
	SourceFamily string   `json:"sourceFamily"`
}

// LocationSettlement is the settlement nearest a position: the platform
// names it by its name and point, without a code.
type LocationSettlement struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Location     Position `json:"location"`
	DistanceM    *int     `json:"distanceM" nullable:"true" doc:"Distance from the asked position in metres, to 100 m (under 50 m to the metre)."`
	SourceFamily string   `json:"sourceFamily"`
}

// LocationData is the data of describeLocation: independent facts, each
// null when none is within its reach.
type LocationData struct {
	Address              *LocationAddress    `json:"address" doc:"The nearest address within 5 km; null when none."`
	Municipality         *LocationSettlement `json:"municipality" doc:"The nearest municipality within 50 km; null when none."`
	District             *LocationPlace      `json:"district" doc:"The nearest district within 100 km; null when none."`
	State                *LocationPlace      `json:"state" doc:"The Land of the district; with no district, the Land whose area is nearest within 250 km, its distance that to the area (0 inside); null when none."`
	MayLieOutsideGermany bool                `json:"mayLieOutsideGermany" doc:"True when the position may lie outside Germany, off the coast or across the border: no Land area covers it (a point on a border is inside). Where no Land area is held: no address within 1.5 km, and at least half of the circle of 15 km around it, in neighbouring eighths, holds none. The facts are then the nearest in Germany and may not describe the position itself. false with meta.partial true may mean that this was not judged, because the source of the Land areas and addresses was not read: the facts may then be the nearest in Germany to a position abroad."`
	Gemeinde             *LocationGemeinde   `json:"gemeinde" doc:"The Gemeinde the position lies in: the one the nearest German address names as its town (inside true), else the nearest Gemeinde within 50 km (inside false), as the site names a point inside Germany; null when none, or when the position may lie outside Germany. It decides the Kreis and the Regierungsbezirk, by its key."`
	Junction             *LocationJunction   `json:"junction" doc:"The nearest motorway junction within 100 km, as listNearby reads junctions (OpenStreetMap's node on the road the LCL places it on, else the gazetteer's point); null when none."`
	GovernmentRegion     *string             `json:"governmentRegion" nullable:"true" doc:"The Regierungsbezirk the Gemeinde lies in; null where its Land has none, or with no Gemeinde."`
	Zone                 *LocationZone       `json:"lowEmissionZone" doc:"The low-emission zone the position lies in, as the platform's description of a position states it; null when the key may read no zone source."`
	BorderGemeinde       *BorderGemeinde     `json:"borderGemeinde" doc:"For a position that may lie outside Germany: the nearest German Gemeinde, by its centroid, within the setting geo.border_gemeinde_m (30 km by default), as the platform's place page names the nearest German town beside such a position; null in Germany, or when none is that near."`
	BorderCrossings      *[]BorderCrossing   `json:"borderCrossings,omitempty" doc:"With include=border_crossings, for a position that may lie outside Germany: the motorway border crossings near it, as the platform's place page lists them: the location code list's motorway points within geo.border_crossings_near_m that lie within geo.border_line_m of the national boundary line, the nearest of each motorway, at most geo.border_crossings_max, nearest first. Empty when none; absent when not asked or in Germany."`
}

// BorderGemeinde is the German Gemeinde nearest a position abroad.
type BorderGemeinde struct {
	Name         string   `json:"name"`
	Code         string   `json:"code" doc:"Its eight-digit official key (AGS)."`
	Location     Position `json:"location" doc:"Its centroid."`
	DistanceM    int      `json:"distanceM" doc:"From the asked position to its centroid, in metres."`
	SourceFamily string   `json:"sourceFamily"`
	Slug         *string  `json:"slug" nullable:"true" doc:"Its place slug, as getPlaceOverview takes it; null when it has no place page."`
}

// BorderCrossing is a motorway border crossing near a position abroad.
type BorderCrossing struct {
	Road      string `json:"road" doc:"The motorway."`
	Name      string `json:"name" doc:"The location code list's name of its point there; empty when the list names none."`
	DistanceM int    `json:"distanceM" doc:"From the asked position, in metres."`
}

// LocationZone is the low-emission-zone verdict at a position.
type LocationZone struct {
	Verdict      string  `json:"verdict" enum:"inside,transfer,outside,unknown" doc:"inside a zone; in an area released at its edge; outside (zone names the nearest within 25 km); unknown: none within 25 km, which is not that there is no zone."`
	Zone         *string `json:"zone" nullable:"true" doc:"The zone's name as the platform prints it (a register zone by its city): the zone it is inside, or the nearest; in a released area, that area's name."`
	ZoneKey      *string `json:"zoneKey" nullable:"true" doc:"The key of that zone row, as getDrivingRules lists it."`
	DistanceM    *int    `json:"distanceM" nullable:"true" doc:"Outside: the distance to the nearest zone in metres; else null."`
	ExemptRoad   *string `json:"exemptRoad" nullable:"true" doc:"The name of an exempt road within 60 m, a road the zone does not apply to."`
	ReleasedArea *string `json:"releasedArea" nullable:"true" doc:"The name of the released area at the zone's edge the position is in."`
	ZoneFacts
}

func locationZone(v *rules.Verdict, a *rules.ZoneAnswer) *LocationZone {
	if v == nil {
		return nil
	}
	name := func(z *rules.Zone) *string {
		if z == nil {
			return nil
		}
		return &z.Name
	}
	out := &LocationZone{Verdict: v.Kind, Zone: name(v.Zone), ZoneKey: zoneKey(v.Zone), ExemptRoad: name(v.ExemptRoad), ReleasedArea: name(v.Transfer), ZoneFacts: zoneFacts(a)}
	if a != nil {
		out.Zone = a.Name
	}
	if v.Kind == "outside" {
		out.DistanceM = &v.Zone.DistanceM
	}
	return out
}

// LocationEnvelope is the enveloped answer of describeLocation.
type LocationEnvelope struct {
	Data  LocationData `json:"data"`
	Meta  DataMeta     `json:"meta"`
	Links Links        `json:"links"`
}

// LocationOutput is the response of describeLocation.
type LocationOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         LocationEnvelope
}

func locationPlace(p *places.Place) *LocationPlace {
	if p == nil {
		return nil
	}
	return &LocationPlace{ID: p.ID, Name: p.Name, Code: p.RegionCode, Location: position(p.Location), DistanceM: p.DistanceM, SourceFamily: p.Family}
}

func registerLocation(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What lies at a position"
	op.Description = "A coordinate as a person understands it: the nearest address, municipality and district, and the district's Land (with no district, the Land whose area is nearest); each fact on its own, null when none is within its reach; the low-emission zone it lies in; and whether the position may lie outside Germany. Needs the scope places."
	featureResponses(api, &op, "Not used by this operation.")
	op.Extensions[counterpartExtension] = "location description"
	huma.Register(api, op, func(ctx context.Context, in *LocationInput) (*LocationOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.Location(ctx, principalFrom(ctx).Key, places.LocationQuery{At: in.point, Border: places.BorderQuery{
			NearM: float64(s.cfg.Geo.BorderGemeindeM), Crossings: slices.Contains(in.Include, "border_crossings"),
			CrossingsMax: s.cfg.Geo.BorderCrossingsMax, Candidates: s.cfg.Geo.BorderCandidates,
			CrossingsNearM: float64(s.cfg.Geo.BorderCrossingsNear), LineM: float64(s.cfg.Geo.BorderLineM)}})
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		return &LocationOutput{CacheControl: noStore, Body: locationEnvelope(s, ctx, a)}, nil
	})
}

// LocationJunction is the nearest motorway junction.
type LocationJunction struct {
	Name         *string  `json:"name" nullable:"true" doc:"Null for an OpenStreetMap node without one: road and number tell it then, where the location code list knows it."`
	Road         *string  `json:"road" nullable:"true" doc:"The motorway it lies on; null for a junction off any motorway that can be named."`
	Number       *string  `json:"number" nullable:"true" doc:"Its number in the BASt Location Code List (A57 30 Köln-Ehrenfeld), credited to that list: stated where the list's points that name the junction lie on one motorway and give it one number, for a junction without a name the points within 500 m; null for a junction of two motorways, one the list numbers nowhere near, or one from the gazetteer."`
	Location     Position `json:"location"`
	DistanceM    int      `json:"distanceM"`
	From         string   `json:"from" enum:"osm,gazetteer" doc:"osm, or gazetteer when no OpenStreetMap junction node is within reach: the gazetteer's points are sparse, so one beyond 15 km may not be the nearest there is."`
	SourceFamily string   `json:"sourceFamily"`
}

// LocationGemeinde is the Gemeinde a position lies in.
type LocationGemeinde struct {
	Name         string  `json:"name"`
	Code         string  `json:"code" doc:"Its eight-digit official key (AGS)."`
	Inside       bool    `json:"inside" doc:"True when the nearest German address names it as its town; false when it is only the nearest Gemeinde."`
	Kreis        *string `json:"kreis" nullable:"true" doc:"The Kreis its key names; null when the gazetteer holds none."`
	Bezirk       *string `json:"bezirk" nullable:"true" doc:"The Regierungsbezirk its key names; null where there is none."`
	SourceFamily string  `json:"sourceFamily"`
	Slug         *string `json:"slug" nullable:"true" doc:"The Gemeinde's place slug (koeln), as listCatalogue kind=places names it and getPlaceOverview takes it; null when the Gemeinde has no place page."`
}

func locationEnvelope(s *server, ctx context.Context, a features.LocationAnswer) LocationEnvelope {
	return LocationEnvelope{Data: locationData(a), Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}
}

// pageWhereabouts is a page's whereabouts block and what it does to the
// page's meta: the page's families with the block's credited (fams),
// partial when something of the page or the block was withheld from the key,
// unread when the block's read failed, and silent, the causes the page itself
// may lack rows for (unanswered).
type pageWhereabouts struct {
	data    *LocationData
	fams    []provenance.Family
	partial bool
	unread  bool
	silent  []string
}

// whereaboutsUnreadDetail is the partial warning of a page whose
// whereabouts did not answer.
const whereaboutsUnreadDetail = "The description of the page's point did not answer; whereabouts is left out."

// meta is the meta of the page as of at: what was withheld from the key, and
// what did not answer (silent, and the block when its read failed).
func (w pageWhereabouts) meta(ctx context.Context, s *server, at time.Time) DataMeta {
	if w.unread {
		w.silent = append(w.silent, whereaboutsUnreadDetail)
	}
	return unanswered(s.dataMeta(ctx, w.fams, at, w.partial, partialDetail), w.silent...)
}

// whereabouts reads the description of a page's point at
// (features.PageLocation) into w, the page's. A read that fails leaves the
// block out and the page standing, partial, as a failed /location read
// takes down its card and not the page: the failure is logged as a part
// that did not answer is, a licence post-check as featureProblem logs it.
func (s *server) whereabouts(ctx context.Context, at geo.Point, w pageWhereabouts) pageWhereabouts {
	where, fams, err := s.features.PageLocation(ctx, principalFrom(ctx).Key, at, w.fams)
	if err != nil {
		return s.whereaboutsRead(ctx, w, nil, err)
	}
	w.fams = fams
	return s.whereaboutsRead(ctx, w, where, nil)
}

// whereaboutsRead is w with the description where a page's answer read for
// it (nil for none), or with its failure err: logged, the block left out
// and the page partial (whereabouts). w.fams are the page's families with
// the description's already among them.
func (s *server) whereaboutsRead(ctx context.Context, w pageWhereabouts, where *features.LocationAnswer, err error) pageWhereabouts {
	if err != nil {
		if errors.Is(err, features.ErrGateViolation) {
			s.log.ErrorContext(ctx, "licence gate post-check aborted a page's whereabouts; they are left out", "requestId", RequestIDFrom(ctx), "error", err)
		} else {
			s.log.WarnContext(ctx, "a page's whereabouts did not answer; they are left out", "requestId", RequestIDFrom(ctx), "error", err)
		}
		w.unread = true
		return w
	}
	if where != nil {
		d := locationData(*where)
		w.data, w.partial = &d, w.partial || where.Meta.Partial
	}
	return w
}

// locationData is describeLocation's data of a.
func locationData(a features.LocationAnswer) LocationData {
	data := LocationData{District: locationPlace(a.District), State: locationPlace(a.State), MayLieOutsideGermany: a.MayLieAbroad, Zone: locationZone(a.Zone, a.ZoneAnswer)}
	if j := a.Junction; j != nil {
		data.Junction = &LocationJunction{Name: j.Name, Road: j.Road, Number: j.Number, Location: position(j.Location), DistanceM: j.DistanceM, From: a.JunctionFrom, SourceFamily: j.Family}
	}
	if g := a.Gemeinde; g != nil {
		data.Gemeinde = &LocationGemeinde{Name: g.Name, Code: g.Code, Inside: g.Inside, Kreis: g.Kreis, Bezirk: g.Bezirk, SourceFamily: g.Family, Slug: g.Slug}
		data.GovernmentRegion = g.Bezirk
	}
	if g := a.BorderGemeinde; g != nil {
		data.BorderGemeinde = &BorderGemeinde{Name: g.Name, Code: g.Code, Location: position(g.At), DistanceM: int(math.Round(g.Metres)), SourceFamily: g.Family, Slug: g.Slug}
	}
	if a.BorderCrossings != nil {
		cs := make([]BorderCrossing, len(a.BorderCrossings))
		for i, c := range a.BorderCrossings {
			cs[i] = BorderCrossing{Road: c.Road, Name: c.Name, DistanceM: int(math.Round(c.Metres))}
		}
		// A pointer, so an empty list is answered [] while one not asked
		// stays absent (omitempty drops an empty slice).
		data.BorderCrossings = &cs
	}
	if p := a.Municipality; p != nil {
		data.Municipality = &LocationSettlement{ID: p.ID, Name: p.Name, Location: position(p.Location), DistanceM: p.DistanceM, SourceFamily: p.Family}
	}
	if v := a.Address; v != nil {
		data.Address = &LocationAddress{Address: Address{Street: v.Street, HouseNumber: v.HouseNumber, Postcode: v.Postcode, Place: v.Place,
			Land: v.Land, Location: position(v.Location), DataAsOf: day(v.DataAsOf), SourceFamily: v.Family}}
		if v.DistanceM != nil {
			data.Address.DistanceM = *v.DistanceM
		}
	}
	return data
}
