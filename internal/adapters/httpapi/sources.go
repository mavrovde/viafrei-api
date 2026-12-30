package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// SourcesInput is the input of listSources.
type SourcesInput struct {
	Domain string `query:"domain" maxLength:"32" pattern:"^[a-z_]+$" example:"roads" doc:"Only the sources of this domain (roads, energy, parking, transit, weather, places, addresses, rules, ...); open enumeration. Without it, every domain."`
}

// SourceRow is one source the key may read.
type SourceRow struct {
	Family          string     `json:"family"`
	Domain          string     `json:"domain" doc:"The domain the family answers for. Empty when the register gives the family none."`
	Publisher       string     `json:"publisher"`
	AttributionText string     `json:"attribution" doc:"The attribution text: show it with any data of the source. Empty when the register holds none: a client then shows the publisher and the licence."`
	Licence         string     `json:"licence"`
	LicenceURL      string     `json:"licenceUrl" format:"uri" doc:"The licence's canonical URL; empty when the register links none (the licence is still named)."`
	ShareAlike      bool       `json:"shareAlike"`
	TermsURL        *string    `json:"termsUrl" nullable:"true"`
	SourceURL       *string    `json:"sourceUrl" nullable:"true" doc:"The page the source's own configuration names for the family (its publisher's dataset or offer page), else the one the source register names; null when none is recorded."`
	DataAsOf        *time.Time `json:"dataAsOf" nullable:"true" doc:"The instant up to which the source's data was last known current; null when never."`
	StaleAfterS     *int64     `json:"staleAfterS,omitempty" doc:"Its design threshold; absent for a source with no fixed interval."`
	Status          string     `json:"status" enum:"green,red,grey" doc:"green: inside its freshness window (or no fixed interval and some data); red: stale; grey: never known current."`

	Shown                bool              `json:"shown" doc:"True when the source's data is answered to this key (after its terms are accepted, where conditions holds accept_terms). False for a source that is only listed: its licence does not allow its data to be answered here."`
	SourceName           *string           `json:"sourceName" nullable:"true" doc:"The name of the source, as its registration gives it; null when none is recorded."`
	PublisherName        *string           `json:"publisherName" nullable:"true" doc:"The publisher's name alone, as the source's registration gives it; null when none is recorded: the attribution then names it. (publisher is the register's longer title.)"`
	DatabaseName         *string           `json:"databaseName" nullable:"true" doc:"The name of the database, where the licence asks for it to be named; null otherwise."`
	CreditPlacement      *string           `json:"creditPlacement" nullable:"true" enum:"at_data" doc:"As meta.attribution[].creditPlacement."`
	CreditPlacementBasis *string           `json:"creditPlacementBasis" nullable:"true" doc:"The words of the source's terms creditPlacement rests on; null when none are recorded."`
	LicenceTextURL       *string           `json:"licenceTextUrl" nullable:"true" doc:"Where the text of the licence can be read. Null when the licence has no text of its own: do not present licenceUrl as one, licenceUrlKind says what it leads to."`
	LicenceURLKind       *string           `json:"licenceUrlKind" nullable:"true" enum:"licence_text,statute,source_terms,provider_page,rights_class" doc:"What licenceUrl leads to: the licence's text, a statute, the source's own terms, a page of the provider, or the description of a class of use of the access point; null when not recorded."`
	ChangesNote          *string           `json:"changesNote" nullable:"true" doc:"The statement that the data was changed, apart from the attribution (which may hold it as well); null when none is recorded."`
	Conditions           []SourceCondition `json:"conditions" doc:"What the licence or the publisher asks beyond the attribution; empty when nothing is recorded."`
	ExportURL            *string           `json:"exportUrl" nullable:"true" doc:"Where the share-alike version of the data is offered; null for a source without that duty."`
	TermsCheckedAt       *string           `json:"termsCheckedAt" nullable:"true" format:"date" doc:"The day the source's terms were last read; null when not recorded."`
	CreditParts          []CreditPart      `json:"creditParts" doc:"Further sources a row of this source may also be credited to, such as the register of location codes that places it or the publisher it relays; an answer's meta.attribution names those it used. Empty when none."`
	Usage                SourceUsage       `json:"usage" doc:"What the source's rows are, so that a client can word and order them without knowing the source by name."`
	SummaryText          *string           `json:"summaryText" nullable:"true" doc:"The attribution to use instead where the source's texts are shown summarised or translated; null when none is recorded: attribution then applies."`
}

// SourceUsage is what a source's rows are.
type SourceUsage struct {
	Scope             string   `json:"scope" enum:"national,land,city" doc:"How far the source reaches. Open enumeration."`
	Precedence        int      `json:"precedence" doc:"As RoadSituation.precedence."`
	Role              string   `json:"role" enum:"sweep,warnings,reference,source" doc:"As meta.freshness[].role."`
	MotorwayOperator  bool     `json:"motorwayOperator" doc:"True for the motorways' own operator."`
	PlannedOnly       bool     `json:"plannedOnly" doc:"True when it publishes plans only."`
	Programme         bool     `json:"programme" doc:"True when its rows are a yearly works programme, whose dates are not yet fixed."`
	Strategy          bool     `json:"strategy" doc:"True when its rows are switched strategies (guidance)."`
	Permit            bool     `json:"permit" doc:"True when its rows are permits: the work may be done in the time, it need not be under way."`
	EndIsNextRead     bool     `json:"endIsNextRead" doc:"True when the end it states is the time of its next reading, not the end of the event."`
	TimeIsPublication bool     `json:"timeIsPublication" doc:"True when the time it states is that of the publication, not of the last change."`
	LiveCaveat        bool     `json:"liveCaveat" doc:"True when its publisher warns that its live figures can be wrong: show the note of the source beside them."`
	Basis             string   `json:"basis" enum:"list,yearly_statistic,check_log,announcement" doc:"As SpeedCamera.basis."`
	MapUse            bool     `json:"mapUse" doc:"False when its rows may not be drawn on a map of other sources' rows: a share-alike database, or a source whose terms say so."`
	Modes             []string `json:"modes" doc:"The modes its punctuality counts cover, where it counts some only."`
}

func usageOf(v features.ListedSource) SourceUsage {
	how := answers.Of(v.Source.Family)
	return SourceUsage{Scope: how.Scope, Precedence: how.DuplicateRank, Role: roleOf(v.Family), MotorwayOperator: how.MotorwayOperator, PlannedOnly: how.Plan == answers.PlansOnly,
		Programme: how.Programme, Strategy: how.Strategy, Permit: how.Permit, EndIsNextRead: how.EndIsNextRead, TimeIsPublication: how.TimeIsPublication, LiveCaveat: how.LiveCaveat,
		Basis: basisOf("", v.Source.Family), MapUse: !how.NoMap && !v.Source.ShareAlike, Modes: nonNil(how.PunctualityModes)}
}

// SourceCondition is one condition of a source.
type SourceCondition struct {
	Kind         string  `json:"kind" enum:"no_redistribution,accept_terms,verbatim_note,share_alike" doc:"no_redistribution: the data may be shown, not passed on. accept_terms: a person must accept text before the data is answered (accept_terms). verbatim_note: show text word for word beside the data. share_alike: a version derived from the data is under the same licence."`
	Text         *string `json:"text" nullable:"true" doc:"The text to show, unaltered; null when only the condition itself is recorded."`
	TextLanguage *string `json:"textLanguage" nullable:"true" doc:"BCP 47 language of text. A condition held in several languages is listed once for each."`
	URL          *string `json:"url" nullable:"true" doc:"The page the condition is published on, or the licence for share_alike; null when none is recorded."`
}

// CreditPart is a further source to credit.
type CreditPart struct {
	Family          string  `json:"family"`
	AttributionText *string `json:"attribution" nullable:"true" doc:"Its attribution; null when that source is not in this list (another domain, or not for this key)."`
}

// shareAlikeTexts are the share-alike sentence in the languages the register
// holds its notes in; the licence is named by the row, and linked.
var shareAlikeTexts = []struct{ lang, before, after string }{
	{"de", "Unsere daraus abgeleitete Fassung steht unter derselben Lizenz: ", "."},
	{"en", "Our version derived from it is available under the same licence: ", "."},
}

// conditionsOf are the conditions of v, in the order of the enumeration.
func conditionsOf(v features.ListedSource) []SourceCondition {
	out := []SourceCondition{}
	if v.Legal.NoRedistribution {
		out = append(out, SourceCondition{Kind: "no_redistribution"})
	}
	for _, t := range v.Terms {
		out = append(out, SourceCondition{Kind: "accept_terms", Text: optional(t.Body), TextLanguage: optional(t.Lang), URL: optional(t.URL)})
	}
	for _, n := range v.Legal.Notes {
		out = append(out, SourceCondition{Kind: "verbatim_note", Text: optional(n.Body), TextLanguage: optional(n.Lang)})
	}
	if said := answers.Of(v.Source.Family).Statement.Text; said != "" {
		out = append(out, SourceCondition{Kind: "verbatim_note", Text: &said, TextLanguage: optional("de")})
	}
	if v.Source.ShareAlike {
		for _, t := range shareAlikeTexts {
			out = append(out, SourceCondition{Kind: "share_alike", Text: optional(t.before + v.Source.Licence + t.after), TextLanguage: optional(t.lang), URL: optional(v.Source.LicenceURL)})
		}
	}
	return out
}

// legal fills what is held of v's terms into r.
func (r *SourceRow) legal(v features.ListedSource) {
	r.Shown, r.SourceName, r.PublisherName, r.DatabaseName = v.Shown, v.Legal.SourceName, v.Legal.PublisherName, optional(v.DatabaseName)
	how := answers.Of(v.Source.Family)
	r.CreditPlacement, r.CreditPlacementBasis = optional(how.CreditPlacement), optional(how.CreditPlacementBasis)
	r.LicenceTextURL, r.LicenceURLKind, r.ChangesNote = v.Legal.TextURL, v.Legal.URLKind, v.Legal.ChangesNote
	r.Conditions, r.CreditParts, r.Usage = conditionsOf(v), []CreditPart{}, usageOf(v)
	if r.PublisherName == nil {
		r.PublisherName = optional(answers.Of(v.Source.Family).PublisherName)
	}
	if v.Source.ShareAlike {
		r.ExportURL = v.Source.ShareAlikeOffer
	}
	if v.Legal.CheckedOn != nil {
		r.TermsCheckedAt = optional(v.Legal.CheckedOn.UTC().Format("2006-01-02"))
	}
	for _, c := range v.CreditParts {
		r.CreditParts = append(r.CreditParts, CreditPart{Family: c.Family, AttributionText: optional(c.AttributionText)})
	}
	if t, ok := v.Translated(); ok {
		r.SummaryText = optional(t.Source.AttributionText)
	}
}

// SourcesEnvelope is the enveloped answer of listSources.
type SourcesEnvelope struct {
	Data  []SourceRow `json:"data"`
	Meta  DataMeta    `json:"meta"`
	Links Links       `json:"links"`
}

// SourcesOutput is the response of listSources.
type SourcesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         SourcesEnvelope
}

func registerSources(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The sources this key may read: attribution, licence, freshness"
	op.Description = "Every source family the key may read, of one domain or all: its publisher, attribution text, licence, terms and conditions, and whether its data is still arriving (green inside its freshness window, red stale, grey never known current). The platform's attribution, coverage and source-status resources. By family."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *SourcesInput) (*SourcesOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		fams, a, err := s.features.Sources(ctx, principalFrom(ctx).Key, in.Domain)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		out := make([]SourceRow, 0, len(fams))
		for _, f := range fams {
			r := SourceRow{Family: f.Source.Family, Domain: f.Source.Domain, Publisher: f.Source.Publisher, AttributionText: f.Source.AttributionText,
				Licence: f.Source.Licence, LicenceURL: f.Source.LicenceURL, ShareAlike: f.Source.ShareAlike, TermsURL: f.Source.TermsURL, SourceURL: f.Source.SourceURL,
				DataAsOf: utc(f.KnownCurrent()), Status: "grey"}
			if !f.NeverStale {
				sec := int64(f.StaleAfter / time.Second)
				r.StaleAfterS = &sec
			}
			if r.DataAsOf != nil {
				r.Status = "green"
				if !f.NeverStale && a.At.Sub(*r.DataAsOf) > f.StaleAfter {
					r.Status = "red"
				}
			}
			r.legal(f)
			out = append(out, r)
		}
		return &SourcesOutput{CacheControl: noStore, Body: SourcesEnvelope{Data: out,
			Meta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
