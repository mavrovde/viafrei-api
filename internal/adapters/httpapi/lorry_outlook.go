package httpapi

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

// ------------------------------------------------------- lorry-ban outlook

// LorryOutlookInput is the input of getLorryBanOutlook.
type LorryOutlookInput struct {
	States string `query:"states" required:"true" maxLength:"47" pattern:"^(0[1-9]|1[0-6])(,(0[1-9]|1[0-6])){0,15}$" example:"09,14" doc:"The Länder the route crosses, by their two-digit official key (01 Schleswig-Holstein … 16 Thüringen), comma-separated; the motorway page asks the Länder of the motorway."`
	Days   int    `query:"days" minimum:"0" maximum:"31" default:"7" doc:"How many days after today the outlook looks ahead; the motorway page asks 7."`
	lands  []string
}

// Resolve reads the Länder, once each, in their asked order.
func (in *LorryOutlookInput) Resolve(huma.Context) []error {
	for _, l := range strings.Split(in.States, ",") {
		if !slices.Contains(in.lands, l) {
			in.lands = append(in.lands, l)
		}
	}
	return nil
}

// LorryBanDay is one ban day of an outlook.
type LorryBanDay struct {
	Date       string   `json:"date" format:"date" doc:"The day, in Europe/Berlin."`
	Sunday     bool     `json:"sunday" doc:"Whether it is a Sunday (§ 30 Abs. 3 StVO)."`
	Holiday    *string  `json:"holiday" nullable:"true" enum:"neujahr,karfreitag,ostermontag,maifeiertag,himmelfahrt,pfingstmontag,fronleichnam,einheit,reformationstag,allerheiligen,weihnacht1,weihnacht2" doc:"The § 30 Abs. 4 StVO holiday that day in a Land of the route; null when none."`
	States     []string `json:"states" doc:"The route's Länder the ban holds in that day: all of them unless it is a Land-only holiday on a weekday."`
	WholeRoute bool     `json:"wholeRoute" doc:"Whether the ban holds in every Land of the route."`
	From       string   `json:"fromLocal" format:"date-time" doc:"The ban's start, 00:00 Europe/Berlin."`
	Until      string   `json:"untilLocal" format:"date-time" doc:"The ban's end, 22:00 Europe/Berlin."`
}

// LorryOutlookData is the answer of getLorryBanOutlook.
type LorryOutlookData struct {
	States     []string      `json:"states" doc:"The asked Länder, once each."`
	Now        *LorryBanDay  `json:"now" doc:"Today's ban while it lasts (before 22:00 Europe/Berlin on a ban day in a Land of the route); null otherwise."`
	Until      *time.Time    `json:"until" nullable:"true" doc:"The end of today's ban, UTC; null when now is."`
	Next       []LorryBanDay `json:"next" doc:"The ban days after today within the window, in order, up to and including the next one on the whole route."`
	Summer     []string      `json:"summerSaturdays" doc:"The Saturdays of the holiday-season ban (Ferienreiseverordnung, 1 July to 31 August, 07:00 to 20:00 Europe/Berlin) in the window, today's while its hours last, up to the first whole-route ban day. The regulation lists the sections it holds on; this answer does not say whether a section of the route is listed."`
	Reviewed   string        `json:"reviewedOn" format:"date" doc:"When the § 30 Abs. 4 StVO holiday table was last read against its source."`
	Disclaimer Disclaimer    `json:"disclaimer"`
}

// LorryOutlookEnvelope is the enveloped answer of getLorryBanOutlook.
type LorryOutlookEnvelope struct {
	Data  LorryOutlookData `json:"data"`
	Meta  DataMeta         `json:"meta"`
	Links Links            `json:"links"`
}

// LorryOutlookOutput is the response of getLorryBanOutlook.
type LorryOutlookOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         LorryOutlookEnvelope
}

// lorryBanDay renders a ban day: its date and its hours in Berlin.
func lorryBanDay(d rules.BanDay) LorryBanDay {
	at := func(h int) string {
		return local(time.Date(d.Day.Year(), d.Day.Month(), d.Day.Day(), h, 0, 0, 0, berlin))
	}
	out := LorryBanDay{Date: d.Day.Format(time.DateOnly), Sunday: d.Sunday, States: d.Lands, WholeRoute: d.WholeRoute,
		From: at(0), Until: at(22)}
	if d.Holiday != "" {
		h := d.Holiday
		out.Holiday = &h
	}
	return out
}

func registerLorryBanOutlook(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The lorry driving ban on a route, today and the next days"
	op.Description = "The § 30 StVO lorry-ban calendar of a route crossing the asked Länder: today's ban while it lasts, the ban days after today up to the next one on the whole route (a Land-only holiday first named with its Länder), and the holiday-season Saturdays, as the platform's motorway page states them. The calendar is the curated rules restated, with their review date and the disclaimer that they are informational, not legal advice. Needs the scope rules."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled).")
	huma.Register(api, op, func(ctx context.Context, in *LorryOutlookInput) (*LorryOutlookOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		o, a, err := s.features.LorryBanOutlook(ctx, principalFrom(ctx).Key, in.lands, in.Days)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		noteChangesAt(ctx, o.ChangesAt)
		d := LorryOutlookData{States: in.lands, Next: make([]LorryBanDay, len(o.Next)), Summer: make([]string, len(o.Summer)),
			Reviewed: rules.LorryBanReviewed, Disclaimer: rules.Disclaimer}
		if o.Now != nil {
			n, u := lorryBanDay(*o.Now), o.Until.UTC()
			d.Now, d.Until = &n, &u
		}
		for i, b := range o.Next {
			d.Next[i] = lorryBanDay(b)
		}
		for i, sd := range o.Summer {
			d.Summer[i] = sd.Format(time.DateOnly)
		}
		return &LorryOutlookOutput{CacheControl: noStore, Body: LorryOutlookEnvelope{
			Data: d, Meta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail), Links: s.selfLink(ctx),
		}}, nil
	})
}
