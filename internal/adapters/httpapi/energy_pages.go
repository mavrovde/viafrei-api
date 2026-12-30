package httpapi

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// The energy objects read by their id: a filling station with its prices and
// a charging site with its points (the site's station and site pages).

// FuelStationInput is the input of getFuelStation.
type FuelStationInput struct {
	ID string `path:"fuelId" maxLength:"120" pattern:"^[A-Za-z0-9:._-]+$" example:"tk-000001" doc:"A filling station's id, as listFuelOptions answers it, or its page's slug (FuelStation.slug). A slug answers the station it is assigned to, with its current slug; a slug published before slugs were stored is read by the ten-letter key it ends with. A slug the station's page had before answers the present slug in meta.page alone, with data null. A slug no station's page ever had is not found."`
}

// PostalAddress is a station's published postal address.
type PostalAddress struct {
	Street   *string `json:"street" nullable:"true" doc:"The street; null when not published."`
	Number   *string `json:"number" nullable:"true" doc:"The house number; null when not published."`
	Postcode *string `json:"postcode" nullable:"true" doc:"The postcode; null when not published."`
	Place    *string `json:"place" nullable:"true" doc:"The town; null when not published."`
}

// FuelStationData is one filling station read by its id.
type FuelStationData struct {
	ID           string        `json:"id"`
	Name         *string       `json:"name" nullable:"true" doc:"The station's name; null when not published."`
	Brand        *string       `json:"brand" nullable:"true" doc:"The brand; null when not published."`
	Address      PostalAddress `json:"address"`
	Location     Position      `json:"location"`
	OpenState    string        `json:"openingState" doc:"open, closed or unknown now, read from the published opening hours, their published exceptions and the public holidays of its Land: unknown when there are none, they do not say what holds that day or they cannot be read, and while meta.page.lastReportedAt is set. Open enumeration."`
	AroundClock  bool          `json:"aroundTheClock" doc:"True when the provider flags the station as open around the clock; false while meta.page.lastReportedAt is set, which then says nothing of its hours."`
	Prices       []FuelPrice   `json:"prices" doc:"Per grade, the newest price reported in the last 72 hours (the platform's held window), by grade; a grade with no price in it is left out, and current says whether a price is inside fuel.price_fresh. Empty while meta.page.lastReportedAt is set. For a key with the scope site, empty when openingState is closed: the site shows a closed station no price; every other key is shown its prices."`
	SourceFamily string        `json:"sourceFamily"`
	Slug         *string       `json:"slug" nullable:"true" doc:"The station's page slug, the key the site's page of the station is addressed by; null when none is assigned."`
	FuelOpening
}

// FuelStationEnvelope is the enveloped answer of getFuelStation.
type FuelStationEnvelope struct {
	Data  *FuelStationData `json:"data" doc:"The station; null when it was asked by an address its page had before: such an answer names the present address in meta.page and gives no datum of the station."`
	Meta  PageMeta         `json:"meta"`
	Links Links            `json:"links"`
}

// FuelStationOutput is the response of getFuelStation.
type FuelStationOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         FuelStationEnvelope
}

func registerFuelStation(api huma.API, s *server, op huma.Operation) {
	op.Summary = "One filling station and its prices"
	op.Description = "One filling station by its id or its page slug (meta.page says whether that is its page's present address): its name, brand, address, opening state now and, per grade, the newest price it reported in the last 72 hours (the site's station page and its price block). A page slug the station had before answers the present one alone (meta.page moved, data null); one whose station its source lists no more answers the station's last facts (name, brand, address, position) with meta.page.lastReportedAt, no price, no opening hours and openingState unknown, for as long as the service waits, 14 days by default, and is gone after that. A withdrawn station asked by its id, or one of a source family the key may not read, is not found. Needs the scope energy."
	op.Extensions[counterpartExtension] = "filling station search"
	featureResponses(api, &op, "No filling station with this id (not-found), or the operation is switched off on this instance (feature-disabled).")
	pageResponses(&op, "The page slug of a filling station that is withdrawn for longer than the service waits, 14 days by default (gone).")
	huma.Register(api, op, func(ctx context.Context, in *FuelStationInput) (*FuelStationOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		key := principalFrom(ctx).Key
		st, a, err := s.features.FuelStation(ctx, key, in.ID, s.cfg.Fuel.PriceHeld)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		if st.ID == "" { // an address its page had before: the present one alone
			return &FuelStationOutput{CacheControl: privateNoStore, Body: FuelStationEnvelope{
				Meta: PageMeta{DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
					Page: notedPage(ctx, pageAddress(in.ID, true, st.Slug, nil))},
				Links: s.selfLink(ctx),
			}}, nil
		}
		prices := make([]FuelPrice, len(st.Prices))
		for i, p := range st.Prices {
			prices[i] = FuelPrice{Fuel: p.Product, PriceEur: p.Price, ReportedAt: p.ObservedAt.UTC(),
				ReportedAtLocal: local(p.ObservedAt), Current: p.Current(a.At, s.cfg.Fuel.PriceFresh)}
		}
		state, opening := fuelOpening(st.Hours, a.At)
		return &FuelStationOutput{CacheControl: privateNoStore, Body: FuelStationEnvelope{
			Data: &FuelStationData{ID: st.ID, Name: st.Name, Brand: st.Brand, Location: position(st.Location),
				Address:   PostalAddress{Street: st.Address.Street, Number: st.Address.HouseNumber, Postcode: st.Address.Postcode, Place: st.Address.City},
				OpenState: state, FuelOpening: opening, AroundClock: st.Hours.WholeDay != nil && *st.Hours.WholeDay, Prices: shownPrices(key.Plan.Has(access.ScopeSite), state, prices), SourceFamily: st.Family, Slug: st.Slug},
			Meta: PageMeta{DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
				Page: notedPage(ctx, pageAddress(in.ID, in.ID != st.ID, st.Slug, st.LastReported))},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// ChargingSiteInput is the input of getChargingSite.
type ChargingSiteInput struct {
	ID string `path:"chargingId" maxLength:"200" pattern:"^[^\\x00-\\x1F\\x7F-\\x9F]+$" example:"charge_alpha:cs-01-0002" doc:"A charging site's id, as listChargingOptions answers it, or its page's slug (ChargingSite.slug: operator, town and street, with a key where two pages would share them). A slug answers the site its place's page stands for, with that page's slug: another slug for it (a renamed operator or street, read by the key it ends with, or another record of its place) answers the site with its current slug. A slug no site carries is not found."`
}

// Resolve refuses an id that is not UTF-8: the pattern reads an invalid
// byte as a replacement character and lets it through, and the database
// then fails the read (22021), a 5xx for one request.
func (in *ChargingSiteInput) Resolve(huma.Context) []error {
	if !utf8.ValidString(in.ID) {
		return []error{&huma.ErrorDetail{Location: "path.chargingId", Message: "is not UTF-8", Value: in.ID}}
	}
	return nil
}

// ChargingSitePage is a charging site as its own page shows it: the site,
// with the places the page names beside it.
type ChargingSitePage struct {
	ChargingSite
	Town        *ChargingTown `json:"town" doc:"The Gemeinde (BKG gazetteer) the site's town names: the first of the five nearest within 20 km whose name is the address's town or starts with it, or with which it starts, at a word boundary. Null when none matches (the town stays text, never a neighbour's page), when the address names no town, or when the key may not read the gazetteer."`
	NearestExit *ChargingExit `json:"nearestExit" doc:"The nearest named motorway junction (BASt location code list) within 3 km. Null when none is that near or the key may not read the list."`
	Whereabouts *LocationData `json:"whereabouts,omitempty" required:"false" doc:"The description of the site's point as describeLocation answers it for the same key, in its data shape (gemeinde, municipality, district, state, junction, low-emission zone, address), its sources credited in meta.attribution; absent when the key has no scope places, may read no places family, or none is read, and when its read fails, the page then partial with a warning saying so."`
}

// ChargingTown is the Gemeinde a charging site's town names.
type ChargingTown struct {
	AGS  string  `json:"ags" pattern:"^[0-9]{8}$" example:"09162000" doc:"The Gemeinde's official key (AGS)."`
	Name string  `json:"name" example:"München"`
	Slug *string `json:"slug" nullable:"true" example:"muenchen" doc:"Its place page's slug; null when none is assigned."`
}

// ChargingExit is the nearest named motorway junction of a charging site.
type ChargingExit struct {
	Road       string  `json:"road" example:"A5" doc:"The motorway."`
	JunctionNo *string `json:"junctionNo" nullable:"true" example:"68" doc:"The junction's number; null when the list gives none."`
	Name       string  `json:"name" example:"Weil am Rhein"`
	Slug       string  `json:"slug" example:"exit-68-weil-am-rhein" doc:"The motorway exit page's path segment under the road (listCatalogue exits)."`
	DistanceM  int     `json:"distanceM" minimum:"0" doc:"Its distance from the site, in metres."`
}

// chargingSitePage is site with ctx.
func chargingSitePage(site ChargingSite, c energy.SiteContext) ChargingSitePage {
	out := ChargingSitePage{ChargingSite: site}
	if t := c.Town; t != nil {
		out.Town = &ChargingTown{AGS: t.AGS, Name: t.Name, Slug: t.Slug}
	}
	if e := c.Exit; e != nil {
		out.NearestExit = &ChargingExit{Road: e.Road, JunctionNo: e.JunctionNo, Name: e.Name, Slug: e.Slug(), DistanceM: e.DistanceM}
	}
	return out
}

// ChargingSiteEnvelope is the enveloped answer of getChargingSite.
type ChargingSiteEnvelope struct {
	Data  ChargingSitePage `json:"data"`
	Meta  PageMeta         `json:"meta"`
	Links Links            `json:"links"`
}

// ChargingSiteOutput is the response of getChargingSite.
type ChargingSiteOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         ChargingSiteEnvelope
}

func registerChargingSite(api huma.API, s *server, op huma.Operation) {
	op.Summary = "One charging site and its points"
	op.Description = "One charging site by its id or its page's slug with its points, their plugs and their last reported availability, its address, the Gemeinde its town names and its nearest motorway junction (each null when none, or when the key may not read the gazetteer or the location code list), and, for a key with the scope site, its page's slug (the site's own page; null for any other key). distanceM is 0. A page slug the site had before answers it too, with its present slug for a key with the scope site: the address asked is then a former one (meta.page.state moved). A site its source stopped listing answers its page slug with its last facts for the time the service waits, 14 days by default, and meta.page.lastReportedAt says since when; after that the slug answers 410 gone. A withdrawn site asked by its id, or one of a source family the key may not read, is not found. Needs the scope energy."
	op.Extensions[counterpartExtension] = "charging station search"
	featureResponses(api, &op, "No charging site with this id (not-found), or the operation is switched off on this instance (feature-disabled).")
	pageResponses(&op, "The page slug of a charging site that has been closed for longer than the service waits, 14 days by default, or whose source has ended and answers no more (gone): the address names no page any more.")
	huma.Register(api, op, func(ctx context.Context, in *ChargingSiteInput) (*ChargingSiteOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.ChargingSite(ctx, principalFrom(ctx).Key, in.ID, s.cfg.Charging.StatusMaxAge)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		a.Items[0].DistanceM = 0
		site := chargingSites(ctx, a, s.cfg.Charging.StatusMaxAge)[0]
		places, fams, err := s.features.ChargingSitePlaces(ctx, principalFrom(ctx).Key, a.Items[0], a.Families)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		w := s.whereabouts(ctx, a.Items[0].Location, pageWhereabouts{fams: fams, partial: a.Partial})
		data := chargingSitePage(site, places)
		data.Whereabouts = w.data
		return &ChargingSiteOutput{CacheControl: noStore, Body: ChargingSiteEnvelope{
			Data: data,
			Meta: PageMeta{DataMeta: w.meta(ctx, s, a.At),
				Page: notedPage(ctx, pageAddress(in.ID, !strings.Contains(in.ID, ":"), a.Items[0].Slug, a.Items[0].LastReported))},
			Links: s.selfLink(ctx),
		}}, nil
	})
}
