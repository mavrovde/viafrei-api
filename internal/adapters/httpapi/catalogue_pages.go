package httpapi

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	refs "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// CatalogueInput is the input of listCatalogue.
type CatalogueInput struct {
	Kind   string `path:"kind" enum:"stations,places,charging,roads,states,exits,fuel,stops" example:"stations" doc:"The kind of record: stations, places (Gemeinden), charging (charging sites), roads (federal and Land roads), states (the sixteen Länder), exits (motorway junctions, a1/exit-145-holz), fuel (filling stations), stops (the stops around a station page, koeln-hbf/de-05315-11201)."`
	Limit  int    `query:"limit" minimum:"1" maximum:"50000" doc:"Most records; default 1000."`
	Cursor string `query:"cursor" pattern:"^[0-9]{1,7}$" doc:"The meta.page.nextCursor of the page before; omit for the first page."`
	// MinPopulation is places only; another kind refuses it.
	MinPopulation int     `query:"min_population" minimum:"0" maximum:"10000000" doc:"Places only: the Gemeinden of at least this many people (one of unknown population counts as 0), the largest of them up to the service's cap (3,000 by default); default 10000 (the site's place index). 0 lists every Gemeinde that has a page, uncapped: the full catalogue, paged with limit and cursor. Another kind refuses it with 400."`
	MinKw         float64 `query:"min_kw" minimum:"0" maximum:"1000" doc:"Charging only: the sites with a point of at least this power, in kW. With min_points a site that meets either of the two is listed. Another kind refuses it with 400."`
	MinPoints     int     `query:"min_points" minimum:"0" maximum:"1000" doc:"Charging only: the sites with at least this many charge points; see min_kw. Another kind refuses it with 400."`
	minPopulation int
}

// Resolve refuses min_kw and min_points on any kind but charging and
// min_population on any but places, and sets the place floor, the default when not asked.
func (in *CatalogueInput) Resolve(ctx huma.Context) []error {
	if in.Kind != string(refs.Charging) {
		for _, name := range []string{"min_kw", "min_points"} {
			if v := ctx.Query(name); v != "" {
				return []error{&huma.ErrorDetail{Location: "query." + name, Message: "only kind charging takes " + name, Value: v}}
			}
		}
	}
	asked := ctx.Query("min_population") != ""
	switch {
	case in.Kind != string(refs.Places) && asked:
		return []error{&huma.ErrorDetail{Location: "query.min_population", Message: "only kind places takes min_population", Value: in.MinPopulation}}
	case in.Kind != string(refs.Places):
	case asked:
		in.minPopulation = in.MinPopulation
	default:
		in.minPopulation = refs.PlacesMinPopulation
	}
	return nil
}

// CatalogueEntry is one record of a kind.
type CatalogueEntry struct {
	Slug          string     `json:"slug" doc:"The record's slug (for a Land's road: <land>/<road>, nw/l249; for a junction: <motorway>/<junction>; for a stop: <station>/<stop key>)."`
	LastModified  *time.Time `json:"lastModified" nullable:"true" doc:"When the record's data last changed; null when unknown. A charging site's is the day (midnight UTC) its data last changed; a stop's is its station record's."`
	Name          *string    `json:"name" nullable:"true" example:"Köln Hbf" doc:"The record's own name, as its register states it: a station's, a place's (as its own page shows it), a junction's (kind exits; null when the list names none) or a Land's in German; null for every other kind."`
	Town          *string    `json:"town" nullable:"true" example:"Köln" doc:"The town of a station's address, as the station register states it; null when it states none, and for every other kind."`
	Category      *int       `json:"category" nullable:"true" minimum:"1" maximum:"7" example:"1" doc:"A station's DB station category (1 the largest, 7 the smallest); null when the register states none, for a station of the timetable alone, and for every other kind."`
	Land          *string    `json:"land" nullable:"true" example:"Nordrhein-Westfalen" doc:"A station's Land, as the station register names it (the station index groups by it); null when it names none, and for every other kind."`
	Municipality  *string    `json:"municipalityCode" nullable:"true" example:"05315000" doc:"A station's municipality key (AGS), as the station register states it (null when it states none); a place's own municipality key (AGS), the Gemeinde its page stands for; null for every other kind."`
	SourceFamily  *string    `json:"sourceFamily" nullable:"true" doc:"The source family a station's record is credited to (the central stop register for a station of the timetable's register, which it keys); its attribution is in meta.attribution. null for every other kind."`
	Permanent     *bool      `json:"permanent,omitempty" doc:"A road's: whether its page holds something lasting, whatever happens on it: at least three named junctions of the location-code list in at least two Gemeinden (roads.lasting_junctions, roads.lasting_towns); or a message ever stored on it, of a source every key may read, that gives a place. false for a road whose messages give no place or are of a source kept to some keys: it is listed only for its situations. A sitemap lists the permanent ones alone, so that no address it lists drops out. The same for every key; listed on its own ground, such a road stays when its situations end. Absent for every other kind, and when no source may decide it."`
	ChargingSites *int       `json:"chargingSites,omitempty" doc:"A place's: how many charging sites we know in the Gemeinde, those listChargingOptions lists with its key as ags. Absent for every other kind, for a key without the scope energy, and while the index of them is not computed yet after a start: absent is not zero."`
	FuelStations  *int       `json:"fuelStations,omitempty" doc:"A place's: how many filling stations we know in the Gemeinde, as chargingSites; listFuelOptions states the same number with its key as ags."`
	OdblDatabases []string   `json:"odblDatabases" doc:"The ODbL databases the entry is shown by, by the name the share-alike offer gives each: OpenStreetMap for a station whose page exists only because a stop was matched to an underground OpenStreetMap station (osm_underground_stations, credited in meta.attribution); empty otherwise and for every other kind."`
}

// CatalogueData is the data member of listCatalogue.
type CatalogueData struct {
	Kind      string           `json:"kind" enum:"stations,places,charging,roads,states,exits,fuel,stops"`
	Total     int              `json:"total" doc:"How many records of the kind there are, of the families the key may read; with min_kw or min_points, of those they keep."`
	Items     []CatalogueEntry `json:"items" doc:"Places by population, the largest first; the Länder by their official key; exits by motorway number, then in road order (the junction number; a junction without one last); stations and roads by slug; charging sites in the charging site list's key order; filling stations and stops by slug."`
	OdblOffer *string          `json:"odblOffer" nullable:"true" doc:"The offer of a machine-readable copy of the ODbL databases the page's entries name, in the answer's language, as the station index states it once under a list naming such a station; null when no entry names one."`
}

// CatalogueMeta is the meta member of listCatalogue.
type CatalogueMeta struct {
	DataMeta
	Page CursorPage `json:"page"`
}

// CatalogueEnvelope is the enveloped answer of listCatalogue.
type CatalogueEnvelope struct {
	Data  CatalogueData `json:"data"`
	Meta  CatalogueMeta `json:"meta"`
	Links Links         `json:"links"`
}

// CatalogueOutput is the response of listCatalogue.
type CatalogueOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         CatalogueEnvelope
}

func registerCatalogue(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The reference records of one kind"
	op.Description = "Every reference record of a kind by its slug, with how many there are and when each one's data last changed: what a client lists, links or counts. stations: the station register's open stations that have a slug; places: the Gemeinden of at least min_population people (default 10,000) that have a slug, the largest up to the service's cap (3,000 by default), each with its municipality key; min_population=0 lists every Gemeinde that has a page, uncapped; charging: the charging sites of the charging site list, a site once, or with min_kw or min_points the large or fast ones alone (503 not-ready with a Retry-After while the index they are chosen from is not computed yet after a start); roads: the federal and Land roads whose page holds something lasting (permanent), whatever happens on them, and those with a situation in force, or one ended in the last seven days; a permanent road's lastModified is its situations', null without one; while the lasting roads are not computed yet after a start the kind answers 503 not-ready with a Retry-After, never without them; states: the sixteen Länder; exits: the named junctions of the location-code list, read live, that have a parking facility (a rest area, lorry park, park and ride or car park of a permitted family whose licence is not share-alike; never a bicycle or sharing site), or a current closure or roadworks site: one placed at the junction in the road operator's closing reading of today or yesterday (Europe/Berlin), begun (never a jam, never a site announced for later); a motorway crossing or fork of several motorways is one junction, at its lowest-numbered motorway; its lastModified is the newest stated start of those sites; fuel: the open filling stations that have a page slug; stops: the stop pages under the station pages, each station's stop families of the bus, tram and U-Bahn within 400 m (eight a mode, the station's own left out, at most eight), as its page lists them, whose key the site answers. Items come in the order data.items states. Needs the scope site, and each kind its own scope: stations and stops transit, places places, charging and fuel energy, roads, states and exits roads (an exit's facilities count with the scope parking too)."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *CatalogueInput) (*CatalogueOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		limit := in.Limit
		if limit == 0 {
			limit = 1000
		}
		offset, _ := strconv.Atoi(in.Cursor)
		p, a, err := s.features.CataloguePage(ctx, principalFrom(ctx).Key, refs.Query{Kind: refs.Kind(in.Kind), Limit: limit, Offset: offset, MinPopulation: in.minPopulation, MinKw: in.MinKw, MinPoints: in.MinPoints})
		if errors.Is(err, features.ErrScopeDenied) {
			return nil, newProblem(ctx, SlugScopeDenied, "The key's plan does not include the scope of "+in.Kind+".", 0)
		}
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		// A list that changes with the clock alone is kept no longer.
		if !p.ChangesAt.IsZero() {
			noteChangesAt(ctx, p.ChangesAt)
		}
		lang := answerLanguage(ctx)
		var offer *string
		items := make([]CatalogueEntry, len(p.Items))
		for i, e := range p.Items {
			dbs, o := transit.OSMStationsODbL(e.OSMDecided, lang)
			if o != "" {
				offer = &o
			}
			items[i] = CatalogueEntry{Slug: e.Slug, Name: e.Name, Town: e.Town, Category: e.Category, Land: e.Land, Municipality: e.Municipality, SourceFamily: e.Family, Permanent: e.Permanent, ChargingSites: e.ChargingSites, FuelStations: e.FuelStations, OdblDatabases: dbs}
			if e.LastModified != nil {
				t := e.LastModified.UTC()
				items[i].LastModified = &t
			}
		}
		data, meta := CatalogueData{Kind: in.Kind, Total: p.Total, Items: items, OdblOffer: offer}, s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail)
		if in.Kind == string(refs.Roads) || in.Kind == string(refs.Places) || in.MinKw > 0 || in.MinPoints > 0 {
			// Which roads last, and what the energy index counts and keeps,
			// changes with a kept read, which no family's version tells: the
			// answer's own content is part of its ETag.
			noteContent(ctx, []any{data, meta.Attribution})
		}
		return &CatalogueOutput{CacheControl: noStore, Body: CatalogueEnvelope{
			Data: data,
			Meta: CatalogueMeta{DataMeta: meta,
				Page: cursorPage(limit, offset, p.HasMore, len(items))},
			Links: s.selfLink(ctx)}}, nil
	})
}
