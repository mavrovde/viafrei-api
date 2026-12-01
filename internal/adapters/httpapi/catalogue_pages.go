package httpapi

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	refs "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// CatalogueInput is the input of listCatalogue.
type CatalogueInput struct {
	Kind   string `path:"kind" enum:"stations,places,charging,roads,states,exits" example:"stations" doc:"The kind of record: stations (the station pages), places (the place pages), charging (the charging site pages), roads (the federal and Land road pages), states (the sixteen Land pages), exits (the motorway exit pages, a1/exit-145-holz)."`
	Limit  int    `query:"limit" minimum:"1" maximum:"50000" doc:"Most records; default 50000."`
	Cursor string `query:"cursor" pattern:"^[0-9]{1,7}$" doc:"The meta.page.nextCursor of the page before; omit for the first page."`
}

// CatalogueEntry is one record of a kind.
type CatalogueEntry struct {
	Slug         string     `json:"slug" doc:"The page's slug (for a Land's road: <land>/<road>, nw/l249)."`
	LastModified *time.Time `json:"lastModified" nullable:"true" doc:"When the record's data last changed; null when unknown. A charging site's is the day (midnight UTC) its data last changed."`
}

// CatalogueData is the data member of listCatalogue.
type CatalogueData struct {
	Kind  string           `json:"kind" enum:"stations,places,charging,roads,states,exits"`
	Total int              `json:"total" doc:"How many records of the kind there are, of the families the key may read."`
	Items []CatalogueEntry `json:"items" doc:"Stations, places and roads in slug order; charging sites in the list's key order; the Länder by their key."`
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
	op.Description = "Every reference record of a kind by its page slug, with how many there are and when each one's data last changed: what a client lists, links or counts (the site's sitemaps, its station count). stations: the station register's open stations with a page; places: the Gemeinden with a place page (10,000 people or more, the 3,000 largest); charging: the charging site pages, a place once; roads: the federal and Land roads with a situation in force, or one ended in the last seven days; states: the sixteen Länder; exits: the motorway junctions (the location-code list's named junctions) whose exit page is indexable, read live: a junction with a parking facility the map may draw (rest area, lorry park), or one whose last-seen day is today or yesterday (Europe/Berlin), a day seeing it when that day's closing reading of the road operator's closure and roadworks lists holds a begun closure or roadworks site placed at it (never a jam, never a site announced for later); its lastModified is the newest stated start of those sites. Each kind needs its scope: stations transit, places places, charging energy, roads, states and exits roads (an exit's facilities count with the scope parking too)."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *CatalogueInput) (*CatalogueOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		limit := in.Limit
		if limit == 0 {
			limit = 50000
		}
		offset, _ := strconv.Atoi(in.Cursor)
		p, a, err := s.features.CataloguePage(ctx, principalFrom(ctx).Key, refs.Query{Kind: refs.Kind(in.Kind), Limit: limit, Offset: offset})
		if errors.Is(err, features.ErrScopeDenied) {
			return nil, newProblem(ctx, SlugScopeDenied, "The key's plan does not include the scope of "+in.Kind+".", 0)
		}
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		items := make([]CatalogueEntry, len(p.Items))
		for i, e := range p.Items {
			items[i] = CatalogueEntry{Slug: e.Slug}
			if e.LastModified != nil {
				t := e.LastModified.UTC()
				items[i].LastModified = &t
			}
		}
		return &CatalogueOutput{CacheControl: noStore, Body: CatalogueEnvelope{
			Data: CatalogueData{Kind: in.Kind, Total: p.Total, Items: items},
			Meta: CatalogueMeta{DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
				Page: cursorPage(limit, offset, p.HasMore, len(items))},
			Links: s.selfLink(ctx)}}, nil
	})
}
