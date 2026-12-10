package httpapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// GemeindeByAGSInput is the input of getPlaceByAgs.
type GemeindeByAGSInput struct {
	AGS string `path:"ags" pattern:"^[0-9]{8}$" example:"05315000" doc:"The Gemeinde's eight-digit official key (AGS)."`
}

// GemeindeByAGS is a Gemeinde named by its official key.
type GemeindeByAGS struct {
	AGS       string   `json:"ags" pattern:"^[0-9]{8}$" example:"05315000" doc:"The Gemeinde's official key (AGS)."`
	Name      string   `json:"name" example:"Köln" doc:"Its name, as the BKG gazetteer writes it."`
	Slug      string   `json:"slug" example:"koeln" doc:"Its place page's slug, as the platform links it: the slug stored for its key, else its name made a slug (a namesake's name is then the address of the choice of every place of that name)."`
	State     string   `json:"state" pattern:"^(0[1-9]|1[0-6])$" example:"05" doc:"Its Land's two-digit key, the first two digits of its official key."`
	StateName string   `json:"stateName" example:"Nordrhein-Westfalen" doc:"Its Land's name in the answer's language (German, or English for en)."`
	Location  Position `json:"location" doc:"Its point, as the gazetteer holds it."`
}

// GemeindeByAGSEnvelope is the enveloped answer of getPlaceByAgs.
type GemeindeByAGSEnvelope struct {
	Data  GemeindeByAGS `json:"data"`
	Meta  DataMeta      `json:"meta"`
	Links Links         `json:"links"`
}

// GemeindeByAGSOutput is the response of getPlaceByAgs.
type GemeindeByAGSOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         GemeindeByAGSEnvelope
}

func registerGemeindeByAGS(api huma.API, s *server, op huma.Operation) {
	op.Summary = "One Gemeinde by its official key"
	op.Description = "The Gemeinde whose official key (AGS) is asked, as the platform names a Gemeinde by its key: its name, its place page's slug, its Land and its point. A key no open Gemeinde of a family the key may read carries is not found. Needs the scope places."
	featureResponses(api, &op, "No open Gemeinde with this key (not-found), or the operation is switched off on this instance (feature-disabled).")
	huma.Register(api, op, func(ctx context.Context, in *GemeindeByAGSInput) (*GemeindeByAGSOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		g, a, err := s.features.GemeindeByAGS(ctx, principalFrom(ctx).Key, in.AGS)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		lang, _ := features.LanguageOf(ctx)
		land, _ := places.LandOf(g.AGS)
		name := land.Name
		if lang == "en" {
			name = land.NameEn
		}
		slug := pagecat.Slugify(g.Name)
		if g.StoredSlug != nil {
			slug = *g.StoredSlug
		}
		return &GemeindeByAGSOutput{CacheControl: noStore, Body: GemeindeByAGSEnvelope{
			Data: GemeindeByAGS{AGS: g.AGS, Name: g.Name, Slug: slug, State: land.AGS, StateName: name, Location: position(g.Location)},
			Meta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail), Links: s.selfLink(ctx),
		}}, nil
	})
}
