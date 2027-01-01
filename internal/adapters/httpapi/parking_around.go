package httpapi

import (
	"context"
	"math"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// NearbyAmenity is an amenity OpenStreetMap maps near a parking site.
type NearbyAmenity struct {
	Kind        string   `json:"kind" enum:"toilet,shower,restaurant,snack,cafe,shop,drinking_water" doc:"Open enumeration; treat an unknown value as other."`
	Name        *string  `json:"name" nullable:"true" doc:"Its own name; null for a place without one, which its kind, operator or brand and street tell then: never made up, and the operator is never a name."`
	Operator    *string  `json:"operator" nullable:"true" doc:"The operator; null when not mapped."`
	Brand       *string  `json:"brand" nullable:"true" doc:"The brand; null when not mapped."`
	Street      *string  `json:"street" nullable:"true" doc:"Its own street; null when not mapped."`
	NearStreet  *string  `json:"nearStreet" nullable:"true" doc:"For a place without a name and a street of its own, the street of the nearest address within 100 m: say \"near\" it, never \"in\" it. Null otherwise, and when no street is known."`
	DistanceM   int      `json:"distanceM" doc:"Distance from the site, in metres."`
	Location    Position `json:"location"`
	OSMDataAsOf *string  `json:"osmDataAsOf" nullable:"true" format:"date" doc:"The day of the OpenStreetMap extract the entry comes from."`
	// What it states of its kind, operator_withheld and operator_private among
	// them.
	MoreFacts map[string]any `json:"moreFacts" nullable:"true" doc:"What the place states of its kind, by name, as in listPois; operator_withheld and operator_private say why no operator is stated. Null when nothing is."`
}

// OSMCarPark is a car park OpenStreetMap maps near the asked position.
type OSMCarPark struct {
	ID          string   `json:"id" doc:"The OpenStreetMap element (node/1, way/2, relation/3)."`
	Name        *string  `json:"name" nullable:"true" doc:"Null for a car park without a name: nearStreet then says where it is."`
	NearStreet  *string  `json:"nearStreet" nullable:"true" doc:"For a car park without a name, its own street, or one of the nearest within 130 m: say \"near\" it, never \"in\" it. Null when it has a name, no street is known, or the list holds more such car parks than the streets one list looks up (parking.street_lookups): then the later unnamed spaces along streets say none, the same on every page, and are entries of their own."`
	Operator    *string  `json:"operator" nullable:"true"`
	Street      *string  `json:"street" nullable:"true"`
	HouseNumber *string  `json:"houseNo" nullable:"true"`
	Postcode    *string  `json:"zip" nullable:"true"`
	Place       *string  `json:"town" nullable:"true"`
	Location    Position `json:"location"`
	DistanceM   int      `json:"distanceM" doc:"Distance from the asked position, in metres."`
	CarParkRule
	StatedFacts
}

// CarParkRule is who may park on an OpenStreetMap car park, by the closed
// lists parking.WhoMayPark, parking.ForVehicles and parking.RuleStatedBy.
type CarParkRule struct {
	WhoMayPark   []string `json:"whoMayPark" nullable:"true" enum:"public,visitors,customers,permit,residents,employees,disabled,delivery,emergency_services,private,not_public,other" doc:"Who may park there, one or several: public = everybody; visitors = who has business there; customers = customers of the shop or house; permit = holders of a permit; residents; employees; disabled = holders of a disabled parking permit; delivery; emergency_services = fire brigade or police; private = only with the owner's leave; not_public = closed to the public, more is not said; other = another group. Null when it is not stated, which is not that everybody may. Open enumeration; treat an unknown value as other."`
	ForVehicles  []string `json:"forVehicles" nullable:"true" enum:"car,electric_car,shared_car,taxi,service_vehicle,lorry,coach,motorhome,bicycle" doc:"The vehicles it is for, where that is stated (a bicycle stand mapped as a car park names bicycle); null when not stated. Open enumeration."`
	RuleStatedBy []string `json:"ruleStatedBy" nullable:"true" enum:"access,name" doc:"What whoMayPark and forVehicles were read from: OpenStreetMap's access tag, or words of the car park's name (Mitarbeiterparkplatz, LKW Parkplatz); null when both are null."`
}

func carParkRule(r parking.Rule) CarParkRule {
	return CarParkRule{WhoMayPark: r.Who, ForVehicles: r.Vehicles, RuleStatedBy: r.StatedBy}
}

// OSMCarParksPage is the page of OpenStreetMap's car parks beside a list.
type OSMCarParksPage struct {
	CursorPage
	Total int `json:"total" doc:"The car parks OpenStreetMap maps within the radius, for every group and vehicle, before same-named ones are listed as one and those that are a listed site are left out."`
}

// ParkingContextItem is a coach place or an on-street bay rule near the
// asked position.
type ParkingContextItem struct {
	Kind         string  `json:"kind" enum:"coach_parking,street_parking,motorhome_parking,bike_parking" doc:"Open enumeration; treat an unknown value as other, and say it by kindName."`
	KindName     *string `json:"kindName" nullable:"true" doc:"What the entry's source calls the kind, in the language asked, else in that of the answer's own texts (meta.language), else in German; null when it names none, as for the coach places and bays."`
	KindLanguage *string `json:"kindNameLanguage" nullable:"true" doc:"The language of kindName (BCP 47); null when kindName is."`
	SourceFamily string  `json:"sourceFamily"`
	ID           string  `json:"id"`
	Variant      *string `json:"variant" nullable:"true" doc:"The publisher's variant of the kind."`
	Name         *string `json:"name" nullable:"true"`
	Ref          *string `json:"ref" nullable:"true"`
	Detail       *string `json:"detail" nullable:"true" doc:"What else the publisher states in words, verbatim in German; null when nothing."`
	// DetailTranslation is additive.
	DetailTranslation *MessageTranslation `json:"detailTranslation,omitempty" doc:"detail in the language asked (lang), names as published: done, pending or none; absent when lang is German or not asked, and when the source may not be translated."`
	Facts             map[string]any      `json:"facts" nullable:"true" doc:"The publisher's facts as published (its period, a coach count, the bays' rules)."`
	Location          Position            `json:"location" doc:"The point of the entry nearest the asked position."`
	DistanceM         int                 `json:"distanceM"`
	SeenAt            time.Time           `json:"publishedSeenAt" doc:"When the entry was last taken from its source, not a date of the publisher in spite of the name: it stands still while the source answers that nothing has changed. Read lastReadAt."`
	LastReadAt        time.Time           `json:"lastReadAt" doc:"When its source was last read successfully with the entry in the list, also when it answered that nothing had changed; not a date the publisher gives (providerUpdatedAt is that one)."`
	ProviderUpdatedAt *time.Time          `json:"providerUpdatedAt" nullable:"true" doc:"The publisher's own date of the entry, or of the list it stands in; null when the source states none. A day stated without a time is the midnight in Berlin that begins it (2024-04-28T22:00:00Z is 29 April 2024): show the day in Berlin time."`
	KindTotal         int                 `json:"kindTotal" doc:"The entries of this kind in its radius (2 km for coach places, 300 m for bays, the kind's own for any other), the bays counted one per bay inside it."`
	KindVariants      map[string]int      `json:"kindVariants" nullable:"true" doc:"kindTotal by variant."`
	PartsInside       int                 `json:"partsInside" doc:"The entry's own bays inside the radius; 1 for an entry not counted by bay."`
}

// ParkingAround is meta.around of listParkingOptions: what the platform's
// parking search shows beside its list.
type ParkingAround struct {
	OSMCarParks  []OSMCarPark         `json:"osmCarParks" nullable:"true" doc:"OpenStreetMap's car parks (ODbL; no occupancy) within the radius that are none of the listed sites, whoever may park there (whoMayPark), with or without a name: those a visitor's car may use first (public, visitors, customers, not stated), then the others, in each part unnamed spaces along a street (moreFacts.parking) last, then nearest first; same-named ones of one rule as one, and the unnamed spaces along one street under one rule as one, the nearest of them; at most the limit, the rest by osmPage; null when not read: a lorry or rest-area question, or a key that may not read OpenStreetMap. Credited in meta.attribution, with its share-alike offer, only when one is listed."`
	OSMPage      *OSMCarParksPage     `json:"osmPage,omitempty" doc:"The page osmCarParks is; the next one is asked with osm_cursor and otherwise the same question. Its total counts the car parks before same-named ones are joined and the listed sites are taken out, so all pages together may list fewer. Absent when osmCarParks is null."`
	OSMDataAsOf  *string              `json:"osmDataAsOf" nullable:"true" format:"date" doc:"The newest OpenStreetMap extract day of the car parks listed; null when none is listed."`
	RoadContext  []ParkingContextItem `json:"roadContext" nullable:"true" doc:"The city's coach places within 2 km and on-street bay rules within 300 m, and, where a source brings them, motorhome places (within roads.context_motorhome_radius_m) and bicycle stands (within roads.context_other_radius_m) unless the source states a radius; three of each at most, the coach places for parking first; empty where no city publishes them; null when not read: a question with a kind, free_min or facilities."`
	DisabledBays *ParkingBaysData     `json:"disabledBays,omitempty" doc:"With include=disabled_bays: the on-street bays reserved for a disabled parking permit within 1000 m, the three nearest, with the counts of every one in that radius, as listParkingBays answers kind=disabled; their families are credited in meta.attribution when one is listed; absent when not asked. A bay is not a car park: never one of the list's sites."`
	ShareAlike   []ShareAlikeParking  `json:"shareAlike" nullable:"true" doc:"With share_alike=apart: the share-alike databases' sites within the radius (the list's filters applied), one block per family, the family with the nearest site first; empty when none lies there; null when not asked."`
}

// ShareAlikeParking is one share-alike family's sites near the position.
type ShareAlikeParking struct {
	SourceFamily string        `json:"sourceFamily" doc:"The family; its attribution, with its share-alike offer, is in meta.attribution."`
	Database     string        `json:"database" enum:"trucklounge,nrw_pr,other" doc:"A short key of two of the share-alike databases, other for every further one: the list does not grow with the sources. What names a database is databaseName, what tells it from another sourceFamily, and its licence is that family's in meta.attribution. Open enumeration; treat an unknown value as other."`
	DatabaseName string        `json:"databaseName" doc:"The database's own name, to print as a name (Trucklounge Ecopark, P+R NRW), as its source states it; empty where it states none."`
	Offer        *string       `json:"offer" nullable:"true" doc:"The offer of the database to print beside the block's sites, in the answer's language (its link word names the page meta.attribution's shareAlikeOffer leads to); null for a source whose licence owes none (CC BY-SA)."`
	Sites        []ParkingSite `json:"sites" doc:"Its sites, nearest first, then by id, at most the limit; never folded with the list's or with each other."`
	HasMore      bool          `json:"hasMore" doc:"True when the radius holds more of its sites than the limit."`
}

func nearbyAmenities(n []parking.Nearby) []NearbyAmenity {
	out := make([]NearbyAmenity, len(n))
	for i, v := range n {
		out[i] = NearbyAmenity{Kind: v.Amenity, Name: v.Name, Operator: v.Operator, Brand: v.Brand, Street: v.Street, NearStreet: v.NearStreet,
			DistanceM: v.Metres, Location: position(v.At), OSMDataAsOf: v.ExtractDate, MoreFacts: v.More}
	}
	return out
}

func osmCarParks(ctx context.Context, rows []parking.OSMCarPark, at time.Time) []OSMCarPark {
	out := make([]OSMCarPark, len(rows))
	for i, v := range rows {
		out[i] = OSMCarPark{ID: v.ID, Name: v.Name, NearStreet: v.NearStreet, Operator: v.Operator, Street: v.Street, HouseNumber: v.HouseNumber, Postcode: v.Postcode,
			Place: v.Place, Location: position(v.At), DistanceM: int(math.Round(v.DistanceM)), CarParkRule: carParkRule(v.Rule),
			StatedFacts: statedFacts(ctx, v.ID, v.Facts, at)}
	}
	return out
}

// parkingAround is meta.around of an answer of the instant at; nil when nothing beside the
// list was asked. The share-alike blocks are named and offered by the facts of
// their own sources, which fams hold as the answer credits them.
func parkingAround(ctx context.Context, a *parking.Around, fams []provenance.Family, language string, at time.Time) *ParkingAround {
	if a == nil {
		return nil
	}
	out := &ParkingAround{}
	if a.OSMAsked {
		out.OSMCarParks = osmCarParks(ctx, a.OSMCarParks, at)
		out.OSMDataAsOf = parking.OSMDataAsOf(a.OSMCarParks)
		page := a.OSMPage
		out.OSMPage = &OSMCarParksPage{CursorPage: cursorPage(page.Limit, page.Offset, page.HasMore, len(a.OSMCarParks)), Total: page.Mapped}
	}
	if a.ShareAlike != nil {
		out.ShareAlike = make([]ShareAlikeParking, len(a.ShareAlike))
		for i, b := range a.ShareAlike {
			sites, _ := rangedParkingSites(ctx, features.Answer[parking.Site]{Items: b.Sites, At: at})
			src := access.Source{Family: b.Family}
			for _, f := range fams {
				if f.Source.Family == b.Family {
					src = f.Source
				}
			}
			key, name := parking.ShareAlikeDatabaseOf(src)
			out.ShareAlike[i] = ShareAlikeParking{SourceFamily: b.Family, Database: key, DatabaseName: name, Sites: sites, HasMore: b.HasMore}
			if offer := parking.ShareAlikeOffer(src, language); offer != "" {
				out.ShareAlike[i].Offer = &offer
			}
		}
	}
	if a.ContextRead {
		out.RoadContext = make([]ParkingContextItem, len(a.Context))
		for i, v := range a.Context {
			out.RoadContext[i] = ParkingContextItem{Kind: v.Kind, SourceFamily: v.Family, ID: v.ID, Variant: v.Variant, Name: v.Name, Ref: v.Ref, Detail: v.Detail, DetailTranslation: messageTranslation(v.DetailTranslation),
				Facts: v.Facts, Location: position(v.At), DistanceM: int(math.Round(v.DistanceM)), SeenAt: v.LastSeenAt.UTC(), LastReadAt: v.ReadAt.UTC(), KindName: v.KindName, KindLanguage: v.KindLanguage, ProviderUpdatedAt: utc(v.ProviderUpdatedAt), KindTotal: v.Total,
				KindVariants: v.Variants, PartsInside: v.PartsIn}
		}
	}
	return out
}

// siteNearby is the amenities near the i-th listed site; nil when not read.
func siteNearby(a *parking.Around, i int) []NearbyAmenity {
	if a == nil || a.Nearby == nil {
		return nil
	}
	return nearbyAmenities(a.Nearby[i])
}
