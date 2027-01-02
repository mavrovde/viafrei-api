package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// The repositories below are the anti-corruption layer: they read the read
// contract and hand the domain its own model, mapping every stored code
// through the domain's mapping (ENV-051). No storage name leaves this package.

// provenanceRows is the provenance read of the families filter selects,
// with the register notes in lang: the attribution (as sourcesRead), the
// publisher's website, the stale bound and the feed status.
func provenanceRows(filter, lang string) string {
	return `
with ` + sourceCTE(srcFreshness) + `,
fresh as (` + freshnessRows + `)
select s.source_ref, s.domain, s.publisher_name, s.attribution_text, s.licence_code, coalesce(` + licenceURL("s.licence_code") + `, s.fact_licence_url),
       s.share_alike_offer_url is not null, s.share_alike_offer_url, s.terms_page, s.website, s.stale_after_s,
       f.data_as_of, f.confirmed_at, ` + familyVersion + `,
       ` + noteArrays(lang) + `
from src s
left join fresh f on f.source_ref = s.source_ref
where ` + filter + `s.publisher_name is not null and s.licence_code is not null
order by s.source_ref`
}

// notesTold are the notes among notes (notesRows) that an answer in lang
// states, of each kind those in one language: the one asked; where the source
// has no text in it, German; where it has no German one, English, else the
// first other language there is. So a note is told once and never left out,
// whatever languages the source states it in. It is the one place that
// chooses a note's language (the list of sources tells every language). A
// purpose note is the provider's own clause and exists in German: it starts
// at German whatever language is asked, so it is the same bytes in every
// language and never a translation (data steward 2026-12-22, api#111 K5 B5).
func notesTold(notes, lang string) string {
	return `(select a.note_kind, a.lang, a.body, rank() over (partition by a.note_kind order by
                      case when a.lang = (select ` + lang + `) and a.note_kind <> 'purpose' then 0 when a.lang = 'de' then 1 when a.lang = 'en' then 2 else 3 end, a.lang) nth
                 from ` + notes + ` a)`
}

// noteArrays are the kinds, the texts and the languages of family s's notes (notesRows) for
// an answer in lang (notesTold), as three arrays in the same order: by the id
// and the facts' notes src holds, as the view of the sources read again for
// each family was half of the statement.
func noteArrays(lang string) string {
	told := notesTold(notesRows("s.register_id", "s.fact_notes"), lang)
	return `array(select n.note_kind from ` + told + ` n where n.nth = 1 order by n.note_kind, n.body),
       array(select n.body from ` + told + ` n where n.nth = 1 order by n.note_kind, n.body),
       array(select n.lang from ` + told + ` n where n.nth = 1 order by n.note_kind, n.body)`
}

// provenanceRead is the provenance of the families $1, the notes in $2.
var provenanceRead = named("api_provenance", provenanceRows("s.source_ref = any((select $1::text[])::text[]) and ", "$2::text"), "text[]", "text")

// Provenance reads the attribution, the notes in lang and the freshness of
// the given families only.
//
// With WithKeeper, a read marked provenance.WithKept comes from the kept read
// of the families and lang (#402) while it holds one, as of that read.
//
// Other answers wait for these reads (a page's cards for the one they share,
// every request for the status read in flight), so they are admitted as the
// request's own even for an answer read below it (admission.Own).
func (s *Store) Provenance(ctx context.Context, families []string, lang string) ([]provenance.Family, error) {
	ctx = admission.Own(ctx)
	if r, ok := s.keptProvenance(ctx, families, lang, s.provenanceAt); ok {
		return r, nil
	}
	if sh := provenance.SharedOf(ctx); sh != nil {
		return sh.Pick(ctx, families, lang, s.provenanceOfAll)
	}
	return s.provenanceAt(ctx, families, lang)
}

// provenanceAllRead is the provenance of every family, the notes in $1: a
// family's row does not depend on the families read with it, so each
// answer's rows are its own read's (TestASharedProvenanceReadIsEachReadsOwn).
var provenanceAllRead = named("api_provenance_all", provenanceRows("", "$1::text"), "text")

// provenanceOfAll reads the provenance of every family in lang, for a
// request that shares one read among its answers (provenance.WithShared):
// with db.provenance_snapshot_ttl, the attribution from its snapshot and
// the data status now (provenanceSplit).
func (s *Store) provenanceOfAll(ctx context.Context, lang string) ([]provenance.Family, error) {
	if s.provSnap.ttl > 0 {
		return s.provenanceSplit(ctx, lang, nil)
	}
	return s.readProvenance(ctx, provenanceAllRead, lang)
}

// provenanceAt reads the provenance of families in lang now (Provenance):
// with db.provenance_snapshot_ttl, the attribution from its snapshot and
// the data status now (provenanceSplit).
func (s *Store) provenanceAt(ctx context.Context, families []string, lang string) ([]provenance.Family, error) {
	if s.provSnap.ttl > 0 {
		return s.provenanceSplit(ctx, lang, wanted(families))
	}
	return s.readProvenance(ctx, provenanceRead, families, lang)
}

// readProvenance runs a provenance statement with args.
func (s *Store) readProvenance(ctx context.Context, st stmt, args ...any) ([]provenance.Family, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]provenance.Family, error) {
		// A failed query surfaces through CollectRows (pgx returns it from
		// rows.Err as well).
		rows, _ := runLast(ctx, tx, st, args...)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (provenance.Family, error) {
			var (
				f                   provenance.Family
				v                   access.Source
				staleAfter          *int64
				kinds, texts, langs []string
				link, domain        *string
				attribution         *string
			)
			err := r.Scan(&v.Family, &domain, &v.Publisher, &attribution, &v.Licence, &link,
				&v.ShareAlike, &v.ShareAlikeOffer, &v.TermsURL, &v.SourceURL, &staleAfter, &f.DataAsOf, &f.ReadAt, &f.Version, &kinds, &texts, &langs)
			v.LicenceURL, v.Domain, v.AttributionText = textOf(link), textOf(domain), textOf(attribution)
			if err == nil {
				s.warnGaps(st.Name, v)
			}
			f.Source = v
			f.StaleAfter, f.NeverStale = threshold(staleAfter)
			f.Notes = notesOf(kinds, texts, langs)
			return f, err
		})
	})
}

// pointFilter is the platform's charging point filter over contract
// charge point p: at least $6 kW, the plug $9, at most $10 kW with a stated
// power, and every term of $13 held ($8 is now, for the free-price age).
var pointFilter = `($6::float8 <= 0 or p.power_max_kw >= $6)
    and ($9::text is null or $9 = any(p.connectors))
    and ($10::float8 <= 0 or nullif(p.power_max_kw, 0) <= $10)
    and ($13::text[] is null or ` + termsHeld + ` @> $13::text[])`

// termsHeld is the array of the charging terms point p meets, the
// platform's rule per term; termsSaid the array of those the register
// states either way (the same rules, not null).
var termsHeld, termsSaid = termsArray("then"), termsArray("is not null then")

// chargeTermRules are the charging terms and the rule of each over a point p:
// true, false, or null where nothing states it.
var chargeTermRules = []struct{ term, rule string }{
	{"open247", `(case p.opening_hours_kind when 'always' then true when 'restricted' then false end)`},
	{"card", `(p.payment_card)`},
	{"free", `(case when p.further_fee then false when p.free_of_charge is not null then p.free_of_charge when p.price_per_kwh > 0 then false
                      when p.price_adhoc_zero = false then false
                      when p.price_adhoc_zero and p.price_updated_at >= $8::timestamptz - interval '` + strconv.Itoa(energy.FreePriceMaxAgeDays) + ` days' then true end)`},
	{"public", `(case p.parking_access when 'public' then true when 'customers' then false end)`},
}

// termsArray is the array of the terms whose rule over point p is followed
// by cond ("then": it holds; "is not null then": it is stated).
func termsArray(cond string) string {
	var of []string
	for _, t := range chargeTermRules {
		of = append(of, `
      case when `+t.rule+` `+cond+` '`+t.term+`' end`)
	}
	return `array_remove(array[` + strings.Join(of, ",") + `]::text[], null)`
}

// ChargingNear reads the charging sites of the given families within the
// radius, nearest first, then by id, each with its charge points (under a
// minimum power only those of at least that power) and their last
// availability report from the same families. next is the earliest report
// of those points dated after now, when one is: the answer changes then.
// inRadius is ChargingInRadius's count of q, carried on the same statement
// (mcp #292); nil when the read listed no site, as no row carried it.
func (s *Store) ChargingNear(ctx context.Context, q energy.Query, families []string, now time.Time) (sites []energy.Site, more bool, next *time.Time, inRadius *int, err error) {
	return s.chargingRead(ctx, chargingNear, q, energy.PublicRef(q.SiteID), families, now)
}

// ChargingOf reads the charging sites ids of the given families whole, each with
// the points q's filters keep, as ChargingNear does: at most q.Limit of them, by
// distance from q's position. One that is closed since is left out.
func (s *Store) ChargingOf(ctx context.Context, ids []string, q energy.Query, families []string, now time.Time) ([]energy.Site, *time.Time, error) {
	q.Filter.OperatorKey, q.Limit = "", len(ids)
	sites, _, next, _, err := s.chargingRead(ctx, chargingOf, q, ids, families, now)
	return sites, next, err
}

// chargingRead runs st, the charging read of which (one site's id, or several)
// (ChargingNear, ChargingOf).
func (s *Store) chargingRead(ctx context.Context, st stmt, q energy.Query, which any, families []string, now time.Time) (sites []energy.Site, more bool, next *time.Time, inRadius *int, err error) {
	var accessCodes []string
	for _, a := range q.Access.Codes() {
		accessCodes = append(accessCodes, string(a))
	}
	f := q.Filter
	var connector, opKey *string
	if f.Connector != "" {
		connector = &f.Connector
	}
	if f.OperatorKey != "" {
		opKey = &f.OperatorKey
	}
	var terms []string
	if len(f.Terms) > 0 {
		terms = f.Terms
	}
	pointFiltered := st.Name == chargingNear.Name && (q.MinKw > 0 || connector != nil || f.MaxKw > 0 || terms != nil)
	type row struct {
		site  energy.Site
		point *energy.ChargePoint
		next  *time.Time
		total *int
	}
	rows, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]row, error) {
		// One statement: the sites (one more than the limit, to tell whether
		// there are more) with their points. A failed query surfaces through
		// CollectRows.
		res, _ := run(ctx, tx, st, q.At.Lat, q.At.Lon, families, float64(q.RadiusM), accessCodes, q.MinKw, q.Limit+1, now,
			connector, f.MaxKw, opKey, pointFiltered, terms, which, q.PageSlugs, sinceOrNil(q.ClosedSince))
		return pgx.CollectRows(res, func(r pgx.CollectableRow) (row, error) {
			var (
				v                       row
				access                  string
				pointID, current, state *string
				power                   *float64
				observed, stated        *time.Time
				family                  *string
				plugs, held, said       []string
				fee                     bool
				prices                  *energy.PublishedPrices
				facts                   placefacts.Columns
			)
			a := &v.site.Address
			err := r.Scan(&v.site.ID, &v.site.Family, &v.site.Name, &v.site.Operator, &access,
				&v.site.Location.Lat, &v.site.Location.Lon, &v.site.DistanceM,
				&pointID, &current, &power, &state, &observed, &family, &v.next, &v.total,
				&a.Street, &a.HouseNumber, &a.Postcode, &a.City, &v.site.Slug, &plugs, &held, &said, &v.site.SourceVersion, &stated, &fee, &prices, &v.site.LastReported,
				&facts.OpeningHours, &facts.Phone, &facts.Wheelchair, &facts.Payment, &facts.Kind)
			v.site.Facts = facts.Read("", nil)
			v.site.Access = energy.MapAccess(access)
			if pointID != nil {
				v.point = &energy.ChargePoint{ID: *pointID, Current: energy.MapCurrent(current), MaxPowerKw: power, ConnectorTypes: plugs, Terms: held, TermsSaid: said, FurtherFee: fee, Prices: energy.PricesOf(prices)}
				if state != nil {
					v.point.Availability = &energy.Availability{State: energy.MapState(*state), ObservedAt: observed.UTC(), StatedAt: stated, Family: *family}
				}
			}
			return v, err
		})
	})
	for i, r := range rows {
		if i == 0 {
			inRadius = r.total
		}
		if len(sites) == 0 || sites[len(sites)-1].ID != r.site.ID {
			if len(sites) == q.Limit {
				// The one site past the limit only tells that there are more.
				more = true
				break
			}
			sites = append(sites, r.site)
		}
		if r.point != nil {
			last := &sites[len(sites)-1]
			last.Points = append(last.Points, *r.point)
		}
		next = earliest(next, r.next)
	}
	if next != nil {
		t := next.UTC()
		next = &t
	}
	return sites, more, next, inRadius, err
}

// sinceOrNil is t for a statement, null when it is not set.
func sinceOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// ChargingSiteOfSlug is the id of the charging site a page slug names
// (chargingSlugOwner): its place's record, "" when the slug names none or
// its key names more than one.
func (s *Store) ChargingSiteOfSlug(ctx context.Context, slug string) (string, error) {
	if !energy.IsPageSlug(slug) {
		return "", nil
	}
	ids, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]string, error) {
		res, _ := run(ctx, tx, chargingSlugOwner, slug, energy.PageKeyOfSlug(slug))
		return pgx.CollectRows(res, func(r pgx.CollectableRow) (string, error) {
			var feed, site string
			err := r.Scan(&feed, &site)
			return energy.SiteRef(feed, site), err
		})
	})
	if err != nil || len(ids) != 1 {
		return "", err
	}
	return ids[0], nil
}

// ChargingInRadius counts the sites of families within q's radius of q's
// position, every filter of q dropped: the list's own sites, the rules every
// read keeps (withdrawn, permitted) included.
func (s *Store) ChargingInRadius(ctx context.Context, q energy.Query, families []string) (int, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (int, error) {
		rows, _ := runLast(ctx, tx, chargingInRadius, q.At.Lat, q.At.Lon, families, float64(q.RadiusM))
		n, err := pgx.CollectOneRow(rows, pgx.RowTo[int])
		return n, err
	})
}

// earliest returns the earlier of a and b, either of which may be nil.
func earliest(a, b *time.Time) *time.Time {
	if a == nil || (b != nil && b.Before(*a)) {
		return b
	}
	return a
}

// parkingHere is the asked position, $1 lat and $2 lon.
const parkingHere = `with here as (select st_setsrid(st_makepoint($2, $1), 4326)::geography g)`

// parkingLocation is a facility's point (its area's point on the surface),
// as the facilities' location indexes hold it.
const parkingLocation = `st_pointonsurface(f.geom::geometry)::geometry(Point,4326)`

// parkingFacilitiesOf are the facilities of the parking tables of set in
// one shape (tbl and raw_id name the row; facility_id is the platform's id,
// the table's prefix and the row's id): the platform's own (not deleted),
// the CC BY-SA and ODbL lists without amenities, and the SID's without an
// operator or a road. The set is every table, the tables of no share-alike
// licence, or the two share-alike ones.
func parkingFacilitiesOf(set parking.Tables) string {
	own := `
  select 'p' tbl, x.id raw_id, 'p:' || x.id facility_id, x.name, x.kind, x.operator, x.road, x.geom, x.source_feed, x.closed_at,
         x.confidentiality, x.facilities, x.facilities_absent, x.external_id, x.capacity_truck
  from parking_facilities x where x.deleted_at is null`
	shared := `
  select 'bysa' tbl, x.id raw_id, 'bysa:' || x.id facility_id, x.name, x.kind, x.operator, x.road, x.geom, x.source_feed, x.closed_at,
         x.confidentiality, '{}'::text[] facilities, '{}'::text[] facilities_absent, x.external_id, x.capacity_truck
  from parking_facilities_bysa x
  union all
  select 'odbl', x.id, 'odbl:' || x.id, x.name, x.kind, x.operator, x.road, x.geom, x.source_feed, x.closed_at, x.confidentiality, '{}'::text[], '{}'::text[], x.external_id,
         x.capacity_truck
  from parking_facilities_odbl x`
	sid := `
  select 'sid', x.id, 'sid:' || x.id, x.name, x.kind, null::text, null::text, x.geom, x.source_feed, x.closed_at, x.confidentiality,
         x.facilities, x.facilities_absent, x.external_id, x.capacity_truck
  from parking_facilities_sid x`
	switch set {
	case parking.TablesOwn:
		return `(` + own + `
  union all` + sid + `)`
	case parking.TablesShareAlike:
		return `(` + shared + `)`
	}
	return `(` + own + `
  union all` + shared + `
  union all` + sid + `)`
}

// parkingStated are the columns that hold what a facility's publisher states
// of it beside its occupancy (parking.Facts), as every list reads them last
// (scanParkingSite), of the row w of parkingStatedOf.
const parkingStated = `w.opening, w.address, w.capacity_total, w.capacity_disabled, w.provider_updated_at, w.last_seen_at, ` +
	`w.phone, w.website, w.wheelchair, w.fee, w.price_text, w.payment, w.facts, w.facts_stated_on`

// parkingStatedOf joins that row (w) to the facility l of the tables of set, by
// its table and key: a list is cut first and these wide columns read of its own
// rows alone. Of the SID's own sites none is read: only the listed fields of
// its data leave the API (#111, K5).
func parkingStatedOf(l string, set parking.Tables) string {
	var parts []string
	for _, t := range []struct {
		tbl, relation string
		shared        bool
	}{{"p", "parking_facilities", false}, {"bysa", "parking_facilities_bysa", true}, {"odbl", "parking_facilities_odbl", true}} {
		if set == parking.TablesAll || t.shared == (set == parking.TablesShareAlike) {
			parts = append(parts, `
  select `+strings.ReplaceAll(parkingStated, "w.", "x.")+` from `+t.relation+` x where `+l+`.tbl = '`+t.tbl+`' and x.id = `+l+`.raw_id`)
		}
	}
	return `left join lateral (` + strings.Join(parts, `
  union all`) + `) w on true`
}

// parkingFacilities are the facilities of every parking table.
var parkingFacilities = parkingFacilitiesOf(parking.TablesAll)

// parkingOccupancy are the occupancy reports of facility f that cond (over
// the reports t) keeps, from the report tables of its own table (the CC
// BY-SA list has none), on each table's key; with newest, only each table's
// newest, so each is one backward probe of its key rather than every report
// sorted. The SID's reports name the platform's own facility (the national
// lorry-parking table, parking_facilities) or a site only the SID's static
// offer carries (parking_facilities_sid): both take their id from the one
// sequence, so a report's id names one site, and a facility of either table
// reads them. Which report is the site's is the caller's order over all of
// them (the newest, whatever its family); the report's own family is its
// gate (source_feed under cond). stated_at is the instant its publisher
// states, else its receipt, and never later: a feed read every few minutes
// repeats the figure of a counter that has been silent for weeks.
func parkingOccupancy(cond string, newest bool) string {
	branch := func(table string, tbls ...string) string {
		b := `select t.observed_at, least(t.feed_ts, t.observed_at) stated_at, ` + parkingCounts + `, t.occupancy_pct, t.status, t.source_feed, t.confidentiality
  from ` + table + ` t where f.tbl in ('` + strings.Join(tbls, `', '`) + `') and t.facility_id = f.raw_id and ` + cond
		if newest {
			b = `(` + b + ` order by t.observed_at desc limit 1)`
		}
		return b
	}
	return `(
  ` + branch("parking_occupancy", "p") + `
  union all
  ` + branch("parking_occupancy_odbl", "odbl") + `
  union all
  ` + branch("parking_occupancy_sid", "p", "sid") + `)`
}

// parkingReadAt are the instant a report o (parkingOccupancy) says how the site
// is, and, where that is not the instant it is stated at, its publisher's stamp:
// it says the same at least since then. A source of sources (an expression,
// text[]) of a maxS over 0 stamps a report with its last
// change, so an unchanged one is the state at its receipt, for at most the
// seconds maxS (bigint[]) names for the source; every other report, and one
// unchanged for longer, is as old as it is stated.
func parkingReadAt(sources, maxS string) string {
	unchanged := `case when o.stated_at < o.observed_at and o.stated_at >= o.observed_at - make_interval(secs => (
           select k.s from unnest(` + sources + `, ` + maxS + `) k(f, s) where k.f = o.source_feed)) then o.stated_at end`
	return `case when (` + unchanged + `) is null then o.stated_at else o.observed_at end observed_at, ` + unchanged + ` unchanged_since`
}

// parkingCounts are the counts of a report t: a total of 0 is no size of a
// car park, and 0 free of it no count.
const parkingCounts = `case when t.spaces_total = 0 and t.spaces_free = 0 then null else t.spaces_free end spaces_free, nullif(t.spaces_total, 0) spaces_total`

// heldFamilies are the families of expr (a text[] expression) their
// source rule gives the key and holds nothing back from: as ruledFamilies,
// and with no hold. A family's rule is the first by priority whose pattern
// it matches; on prod matching every rule of every family was most of a
// parking read. Only a rule that keeps rows back (keepsBack) can refuse a
// family, and few do: a family that matches none of those is given by
// whichever rule is its first, or by none, so its first rule is looked for
// only when it matches one.
func heldFamilies(expr string) string {
	return `select coalesce(array_agg(x.f), '{}') f from unnest(` + expr + `) x(f)
 where ` + ruledOr("x.f", rulingHeld, notHeld("x.f"))
}

// notHeld is whether heldFamilies gives the family expr, asked of the rules
// themselves.
func notHeld(expr string) string {
	return `not exists (select from contract_source_rules k where case when ` + keepsBack + ` then ` + expr + ` ~ k.pattern else false end)
    or not coalesce((select ` + keepsBack + ` from contract_source_rules k where ` + expr + ` ~ k.pattern order by k.priority limit 1), false)`
}

// keepsBack is whether the source rule k keeps a family's rows from the key:
// excluded, withheld, held, or for ViaFrei's own keys alone and the key none.
const keepsBack = `(coalesce(k.excluded, false) or coalesce(k.display_class, 'open') = 'withhold' or k.hold_reason is not null
      or not (coalesce(k.audience, 'public') = 'public' or ` + ownKeyOn + `))`

// parkingKept is a facility's or a report's own rule over alias a with the
// family column col: of the families fams, and not confidential.
func parkingKept(a, col, fams string) string {
	return a + `.` + col + ` = any((` + heldFamilies(fams) + `)::text[]) and coalesce(` + a + `.confidentiality, 'noRestriction') = 'noRestriction'`
}

// parkingWhere is the where of a parking read past its gates, and its order:
// $5 the radius, $7 the stored kind or null, $8 the amenities or null, $9
// the road or empty; a road read's $10 is the road's line (hex EWKB, null
// without one), from the road snapshot. A road read keeps the platform's
// corridor (CorridorM of one of the road's location-code points, which only
// the platform's own parking family is matched by, or filed under the road
// by its source) and is in name order, unnamed last; a position read keeps
// the radius and is nearest first. Both then go by id. The corridor's
// facilities are read once, each of the road's points looking its
// neighbours up on the facilities' location index, not each facility
// testing every point of the road (on prod about 130 points for each of
// 6 000 facilities, past the request deadline).
func parkingWhere(q parking.Query) (where, order string) {
	filters := `($7::text is null or f.kind = $7) and ($8::text[] is null or f.facilities @> $8)`
	if q.Road == "" {
		return `$9 = '' and st_dwithin(` + parkingLocation + `::geography, here.g, $5) and ` + filters, parkingDistance(q) + `, f.facility_id`
	}
	return `$5 >= 0 and f.tbl in ('p', 'sid') and (f.road = $9 or ` + parkingCorridorIDs("$10") + `) and ` + filters, `f.name nulls last, f.facility_id`
}

// parkingCorridorIDs is whether the facility f lies in the corridor of the
// road's line (the parameter line): one of the platform's own table
// (parkingCorridorPairs), or one only the SID's static offer carries
// (parkingCorridorSID), which has no road of its own (#562). Both tables
// number their facilities from one sequence, so an id names one of them.
func parkingCorridorIDs(line string) string {
	return `f.raw_id = any(array(
    select x.id ` + parkingCorridorPairs(line) + `)) or f.raw_id = any(array(
    select x.id ` + parkingCorridorSID(line) + `))`
}

// parkingCorridorSID is the from of the pairs of the line's points (d) with
// the SID's own facilities (x, its point g) within CorridorM of them. Their
// table has no index by location, so the few in a box around the line are
// taken first and only those in a box around a point are measured (0.03
// degrees is more than CorridorM anywhere in Germany): one distance to all
// the points together took 70 ms for 100 sites, and the line parsed anew for
// every site 40 ms.
func parkingCorridorSID(line string) string {
	return `from (select x.id, x.p, x.p::geography g
       from (select x.id, ` + strings.Replace(parkingLocation, "f.", "x.", 1) + ` p from parking_facilities_sid x where x.closed_at is null) x
      where x.p && (select st_expand(` + line + `::text::geometry, 0.03)) offset 0) x
    join (select d.geom::geography g, st_expand(d.geom, 0.03) box from st_dumppoints(` + line + `::text::geometry) d offset 0) d
      on x.p && d.box and st_dwithin(x.g, d.g, ` + strconv.Itoa(parking.CorridorM) + `)`
}

// parkingCorridorPairs is the from of the corridor's pairs over the road's
// line (the parameter line): each of its points joined to the platform's
// facilities within CorridorM of it (x), each point looking its neighbours
// up on the facilities' location index.
func parkingCorridorPairs(line string) string {
	return `from st_dumppoints(` + line + `::text::geometry) d
    join parking_facilities x on x.closed_at is null and x.deleted_at is null
     and st_dwithin(` + strings.Replace(parkingLocation, "f.", "x.", 1) + `::geography, d.geom::geography, ` + strconv.Itoa(parking.CorridorM) + `)`
}

// parkingCorridorNear is the corridor read's distances (named near): each
// facility of the corridor's pairs (parkingCorridorPairs, over $12) once,
// with its least distance to a point of the line. The read's where keeps
// its ids and its order reads its distance, so the line's points are
// dumped and matched once, on the location index, not once more for each
// facility kept (on prod about 260 points for each of 345 sites, 440 ms of
// the read's 480). points, when not empty, is a condition on the line's
// points d: only those are matched.
//
//nolint:misspell // materialized is the SQL keyword
func parkingCorridorNear(points string) string {
	if points != "" {
		points = `
  where ` + points
	}
	return `,
near as materialized (
  select x.id, min(st_distance(` + strings.Replace(parkingLocation, "f.", "x.", 1) + `::geography, d.geom::geography)) dist
  ` + parkingCorridorPairs("$12") + points + `
  group by x.id
  union all
  select x.id, min(st_distance(x.g, d.g))
  ` + parkingCorridorSID("$12") + `
  group by x.id)`
}

// parkingCorridorAround are the two conditions of a corridor read of the
// sites within $5 metres of the position (here), every site when $5 is 0:
// on a point d of the line, and on a site f. A site within $5 of the
// position and CorridorM of a point of the line has that point, and the
// point nearest to it, within $5 and CorridorM of the position, so its
// distance to the line is the whole road's.
func parkingCorridorAround() (points, sites string) {
	return `$5 <= 0 or st_dwithin(d.geom::geography, (select h.g from here h), $5 + ` + strconv.Itoa(parking.CorridorM) + `)`,
		`($5 <= 0 or st_dwithin(` + parkingLocation + `::geography, here.g, $5))`
}

// renumbered is sql with each parameter of kept (ascending, every one sql
// names) numbered by its place in kept: a statement built from another's
// text with fewer parameters.
func renumbered(sql string, kept []int) string {
	return parameter.ReplaceAllStringFunc(sql, func(p string) string {
		n, _ := strconv.Atoi(p[1:])
		i := slices.Index(kept, n)
		if i < 0 {
			panic("renumbered: " + p + " is not kept")
		}
		return "$" + strconv.Itoa(i+1)
	})
}

// shiftParams moves the where's $7..$10 to $8..$10 and $12, the positions
// the list read gives them after its own $7 and $11.
func shiftParams(where string) string {
	return strings.NewReplacer("$10", "$12", "$7", "$8", "$8", "$9", "$9", "$10").Replace(where)
}

// parkingArgs appends a road read's line ($10 of parkingWhere) to args (a
// position read's where names no $10), then the withheld families, every
// read's last parameter.
func parkingArgs(q parking.Query, line *string, args ...any) []any {
	if q.Road != "" {
		args = append(args, line)
	}
	return append(args, parkingWithheld(q))
}

// parkingWithheld is q's withheld families, never null: a null array would
// make every report's family test unknown.
func parkingWithheld(q parking.Query) []string {
	if q.Withheld == nil {
		return []string{}
	}
	return q.Withheld
}

// parkingDisclosed is true when the report o (the site's newest) is of no
// withheld family (the text[] parameter w): a free-space filter and a
// road's scope read only such a report, so neither tells what a withheld
// one says; a site with none is not disclosed either way (null).
func parkingDisclosed(w string) string {
	return `o.source_ref <> all(` + w + `)`
}

// parkingStatus is a report's state over the reports o, the platform's
// mapping.
const parkingStatus = `case when o.status is null then 'unknown' when o.status ~* 'almost|filling' then 'filling'
       when o.status ~* 'full' then 'full' when o.status ~* 'closed' then 'closed'
       when o.status ~* '(free|available|open|vacant)' then 'free' when o.status ~* 'unknown' then 'unknown' else 'other' end`

// parkingStale is the stale bound (seconds) of the family o.source_ref, as
// the published register states it: its own among staleS (bigint[], beside the
// sources, text[]; 0 for none), else three of its cadence, the register's
// else the feed status's; no row when the family is not published.
func parkingStale(sources, staleS string) string {
	return `select coalesce((select nullif(k.s, 0) from unnest(` + sources + `, ` + staleS + `) k(f, s) where k.f = c.source_ref),
               3 * coalesce(c.cadence_s, ` + feedCadence("c.source_ref") + `)) stale_after_s
        from contract_sources c
        where c.source_ref = o.source_ref and coalesce(c.licence_code, '') !~* '^pending'
          and not coalesce((select k.excluded from contract_source_rules k where c.source_ref ~ k.pattern order by k.priority limit 1), false)`
}

// parkingReading is today's rule of a site's newest reading over the
// reports t at the request's instant at: one of the two days up to at (a
// report older than that is not the site's reading, and the site answers
// none; the parking read's occupancy window), and one that says something.
// A stated total of 0 with no free count is no reading unless it reports
// the site closed; a reading states a free count, a percentage, a status
// word of occupancy (closed, or one that lights the parking lamp) or an
// implausible figure, which the answer shows in place of the figure. An
// open or unknown status with no count is a heartbeat, never the reading,
// so it cannot hide the last real count.
func parkingReading(t, at string) string {
	return t + `.observed_at > ` + at + ` - interval '2 days' and ` + t + `.observed_at <= ` + at + `
    and not (` + t + `.spaces_total is not distinct from 0 and coalesce(` + t + `.spaces_free, 0) = 0 and ` + t + `.status is distinct from 'closed')
    and (` + t + `.spaces_free is not null or ` + t + `.occupancy_pct is not null
         or coalesce(` + t + `.status in ('closed', 'spacesAvailable', 'almostFull', 'full', 'fullAtEntrance', 'overcrowded'), false)
         or coalesce(` + t + `.implausible_fields && array['occupancy_pct', 'spaces_free', 'spaces_total']::text[], false))`
}

// parkingNext is the earliest report after now of a facility the read
// keeps; parkingList the facilities, each with its newest report. With
// nearest, the road's list in the motorway page's order and cut, and no
// next statement of its own.
func parkingStatements(road, nearest bool) (next, list stmt) {
	return parkingStatementsOf(road, nearest, parking.TablesAll)
}

// parkingTableNames name a list read over a set other than every table.
var parkingTableNames = map[parking.Tables]string{parking.TablesAll: "", parking.TablesOwn: "_own", parking.TablesShareAlike: "_share_alike"}

// parkingStatementsOf are parkingStatements over the tables of set.
func parkingStatementsOf(road, nearest bool, set parking.Tables) (next, list stmt) {
	q := parking.Query{}
	name := "near"
	if road {
		q.Road, name = "road", "road"
	}
	name += parkingTableNames[set]
	where, order := parkingWhere(q)
	here, listWhere := parkingHere, shiftParams(where)
	nt := []string{"float8", "float8", "text[]", "text[]", "float8", "timestamptz", "text", "text[]", "text"}
	lt := []string{"float8", "float8", "text[]", "text[]", "float8", "int", "timestamptz", "text", "text[]", "text", "bigint"}
	if road {
		nt, lt = append(nt, "text"), append(lt, "text")
	}
	// The withheld families (parking.Query.Withheld) are each read's last
	// parameter, after a road read's line.
	nt, lt = append(nt, "text[]"), append(lt, "text[]")
	nw, lw := "$"+strconv.Itoa(len(nt)), "$"+strconv.Itoa(len(lt))
	// Behind them the list reads the sources that stamp changes alone
	// (parkingReadAt).
	lt = append(lt, "text[]", "bigint[]", "bigint[]")
	qf, qs, ql := "$"+strconv.Itoa(len(lt)-2), "$"+strconv.Itoa(len(lt)-1), "$"+strconv.Itoa(len(lt))
	// The list's order once more, over the rows it was cut to (k, c1 the id).
	key, placed := `null::float8`, `l.c8, l.c1`
	if road {
		placed = `l.c3 nulls last, l.c1`
	}
	if nearest {
		// The motorway page's cut (MOTORWAY_PARKING_SQL): the road-filed
		// sites no point of the line ($12) is near first, then the nearest,
		// both read from the corridor's distances (parkingCorridorNear).
		corridor := parkingCorridorIDs("$12")
		here, listWhere = parkingHere+parkingCorridorNear(""), swapOnce(listWhere, corridor, `f.raw_id = any(array(select n.id from near n))`)
		key, placed = `(select n.dist from near n where n.id = f.raw_id)`, `l.k nulls first, l.raw_id`
		name, order = "corridor", key+` nulls first, f.raw_id`
	}
	nextSQL := parkingHere + `
select min(nx.next_at)
from ` + parkingFacilitiesOf(set) + ` f
cross join here
cross join lateral (
  select min(o.observed_at) next_at
  from ` + parkingOccupancy(parkingKept("t", "source_feed", "$4")+` and t.observed_at > $6 and t.source_feed <> all(`+nw+`)`, false) + ` o) nx
where f.closed_at is null and f.geom is not null
  and ` + parkingKept("f", "source_feed", "$3") + `
  and ` + where
	// The list's parts that read a site's newest report: the columns, the
	// read itself and the free-space filter. A sites-only read (sites)
	// answers the columns null and has neither of the other two.
	percentCol := `o.occupancy_pct, o.unchanged_since`
	reportCols, staleCol := `o.free_spaces, o.total_spaces, o.occupancy_status, o.observed_at, o.source_ref`,
		`case when o.observed_at is not null then o.observed_at < $7 - make_interval(secs => coalesce((select max(s.stale_after_s) from (`+parkingStale(qf, ql)+`) s), `+strconv.Itoa(parking.UnknownStaleS)+`)) end`
	report := `
left join lateral (
  select o.spaces_free free_spaces, o.spaces_total total_spaces, ` + parkingStatus + ` occupancy_status, ` + parkingReadAt(qf, qs) + `, o.source_feed source_ref,
         o.occupancy_pct::float8 occupancy_pct
  from ` + parkingOccupancy(parkingKept("t", "source_feed", "$4")+` and `+parkingReading("t", "$7"), true) + ` o
  order by o.observed_at desc
  limit 1) o on true`
	freeMin := `
  and ($6 <= 0 or (` + parkingDisclosed(lw) + ` and o.free_spaces >= $6 and (
        select s.stale_after_s is null or o.observed_at >= $7 - make_interval(secs => s.stale_after_s)
        from (` + parkingStale(qf, ql) + `) s)))`
	listOf := func(here, listWhere, reportCols, staleCol, percentCol, report, freeMin string) string {
		return here + `
select l.c1, l.c2, l.c3, l.c4, l.c5, l.c6, l.c7, l.c8, l.c9, l.c10, l.c11, l.c12, l.c13, l.c14, l.c15, l.c16, l.c17, l.c18, l.c19, l.c20, l.c21, l.c22, l.c23,
       ` + parkingStated + `
from (
select f.tbl, f.raw_id, ` + key + ` as k, f.facility_id, f.source_feed, f.name, f.operator,
       case f.kind when 'car_park' then 'garage' when 'rest_area' then 'rest_area' when 'park_and_ride' then 'park_and_ride' when 'truck' then 'truck_parking' else 'other' end,
       st_y(` + parkingLocation + `), st_x(` + parkingLocation + `),
       ` + parkingDistance(q) + `,
       ` + reportCols + `,
       f.facilities, f.facilities_absent, f.kind, f.external_id, f.tbl in ('bysa', 'odbl'),
       ` + staleCol + `,
       f.road, case when f.capacity_truck > 0 then f.capacity_truck end, ` + percentCol + `
from ` + parkingFacilitiesOf(set) + ` f
cross join here` + report + `
where f.closed_at is null and f.geom is not null
  and ` + parkingKept("f", "source_feed", "$3") + `
  and ` + listWhere + freeMin + `
order by ` + order + `
limit $11
) l(tbl, raw_id, k, c1, c2, c3, c4, c5, c6, c7, c8, c9, c10, c11, c12, c13, c14, c15, c16, c17, c18, c19, c20, c21, c22, c23)
` + parkingStatedOf("l", set) + `
order by ` + placed
	}
	listSQL := listOf(here, listWhere, reportCols, staleCol, percentCol, report, freeMin)
	list = named("api_parking_"+name, opaqued(listSQL, lt...), lt...)
	if nearest {
		// The road's next report is the road read's (parkingNextRoad). The
		// sites alone (parking.Query.SitesOnly): the same sites in the same
		// order, with no report read and none of its parameters ($4 the
		// reports' families, $6 the free spaces, $7 the instant, $13 the
		// withheld families), the others numbered anew in their order; and
		// only those within $5 of the position when one is given
		// (parkingCorridorAround). On prod a site's newest report was 97 of
		// 100 buffers of the read.
		points, around := parkingCorridorAround()
		kept := []int{1, 2, 3, 5, 8, 9, 10, 11, 12}
		st := make([]string, len(kept))
		for i, n := range kept {
			st[i] = lt[n-1]
		}
		sitesSQL := renumbered(listOf(parkingHere+parkingCorridorNear(points), listWhere+`
  and `+around, `null::int, null::int, null::text, null::timestamptz, null::text`, `null::boolean`, `null::float8, null::timestamptz`, ``, ``), kept)
		return named("api_parking_corridor_sites", opaqued(sitesSQL, st...), st...), list
	}
	return named("api_parking_next_"+name, opaqued(nextSQL, nt...), nt...), list
}

// The parking reads, built once: by position and along a road.
var (
	parkingNextNear, parkingNear = parkingStatements(false, false)
	parkingNextRoad, parkingRoad = parkingStatements(true, false)
	// The corridor's read has no next statement of its own: its first is
	// the read of the sites alone (parking.Query.SitesOnly).
	parkingCorridorSites, parkingCorridor = parkingStatements(true, true)
	parkingRoadScope                      = parkingScopeStatement()
	// A position read split by licence (parking.Query.Tables): the tables
	// of no share-alike licence, and the share-alike ones; their next
	// report is the whole circle's (parkingNextNear).
	_, parkingNearOwn        = parkingStatementsOf(false, false, parking.TablesOwn)
	_, parkingNearShareAlike = parkingStatementsOf(false, false, parking.TablesShareAlike)
	parkingNearOf            = map[parking.Tables]*stmt{parking.TablesAll: &parkingNear, parking.TablesOwn: &parkingNearOwn, parking.TablesShareAlike: &parkingNearShareAlike}
)

// parkingScopeStatement counts what the road's list (parkingRoad) keeps
// over every page, with its arguments but the limit ($11): the sites, and
// those without a report of free spaces (none read, or one that states none)
// (#319). It reads the list's own rows: the same filters, the same report
// of each site, no order and no limit.
func parkingScopeStatement() stmt {
	where, _ := parkingWhere(parking.Query{Road: "road"})
	sql := parkingHere + `
select count(*)::int, (count(*) filter (where o.free_spaces is null or not ` + parkingDisclosed("$13") + `))::int
from ` + parkingFacilities + ` f
cross join here
left join lateral (
  select o.spaces_free free_spaces, ` + parkingReadAt("$14", "$15") + `, o.source_feed source_ref
  from ` + parkingOccupancy(parkingKept("t", "source_feed", "$4")+` and `+parkingReading("t", "$7"), true) + ` o
  order by o.observed_at desc
  limit 1) o on true
where f.closed_at is null and f.geom is not null
  and ` + parkingKept("f", "source_feed", "$3") + `
  and ` + shiftParams(where) + `
  and ($6 <= 0 or (` + parkingDisclosed("$13") + ` and o.free_spaces >= $6 and (
        select s.stale_after_s is null or o.observed_at >= $7 - make_interval(secs => s.stale_after_s)
        from (` + parkingStale("$14", "$16") + `) s)))`
	sql = renumbered(sql, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12, 13, 14, 15, 16})
	t := []string{"float8", "float8", "text[]", "text[]", "float8", "int", "timestamptz", "text", "text[]", "text", "text", "text[]", "text[]", "bigint[]", "bigint[]"}
	return named("api_parking_road_scope", opaqued(sql, t...), t...)
}

// ParkingRoadScope counts the sites q's road list keeps over every page
// (parking.Scope): the sites of the families listed, those without a report
// of free spaces read from the families occupancy. A site whose report is read from a family whose terms are
// not accepted (absent from occupancy) is read without one, so the count
// reveals nothing the terms hold back.
func (s *Store) ParkingRoadScope(ctx context.Context, q parking.Query, listed, occupancy []string, now time.Time) (parking.Scope, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return parking.Scope{}, err
	}
	line := shapes[q.Road].line
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (parking.Scope, error) {
		stamps := answers.Current().Readings()
		var v parking.Scope
		err := runRow(ctx, tx, parkingRoadScope, q.At.Lat, q.At.Lon, listed, occupancy, float64(q.RadiusM), q.FreeMin, now,
			parkingKind(q), parkingAmenities(q), q.Road, line, parkingWithheld(q), stamps.Source, stamps.UnchangedMaxS, stamps.StaleS).Scan(&v.Sites, &v.WithoutOccupancy)
		return v, err
	})
}

// parkingDistance is the distance column: the metres from the asked
// position, or 0 along a road, where no point was asked.
func parkingDistance(q parking.Query) string {
	if q.Road != "" {
		return `0`
	}
	return `round(st_distance(` + parkingLocation + `::geography, here.g))::int`
}

// parkingKind is the stored kind a query keeps, or nil for every kind.
func parkingKind(q parking.Query) *string {
	if k := parking.FilterKind(q.Kind); k != "" {
		return &k
	}
	return nil
}

// parkingAmenities is the amenities a query asks for, or nil for none.
func parkingAmenities(q parking.Query) []string {
	if len(q.Amenities) == 0 {
		return nil
	}
	return q.Amenities
}

// ParkingNear reads the parking sites of the listed families within the
// radius, nearest first, then by id, each with its last occupancy report
// from the occupancy families. next is the earliest occupancy report dated
// after now of any site within the radius, whether the free_min filter keeps
// it or not, when one is: the answer may change then.
func (s *Store) ParkingNear(ctx context.Context, q parking.Query, listed, occupancy []string, now time.Time) (sites []parking.Site, more bool, next *time.Time, err error) {
	if q.Circle() {
		as, err := s.ParkingCircles(ctx, []parking.Query{q}, listed, occupancy, now)
		if err != nil {
			return nil, false, nil, err
		}
		return as[0].Sites, as[0].More, as[0].Next, nil
	}
	type answer struct {
		sites []parking.Site
		next  *time.Time
	}
	// The road's line is read before the read's own transaction: a cold
	// snapshot is a read of its own.
	var line *string
	if q.Road != "" {
		shapes, err := s.roadShapes(ctx)
		if err != nil {
			return nil, false, nil, err
		}
		line = shapes[q.Road].line
	}
	a, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (answer, error) {
		var a answer
		// The earliest future report, before the free_min filter: a site it
		// leaves out may qualify once a later report takes effect. A failure
		// aborts the transaction, so the next statement fails too and both
		// surface together.
		next, list := parkingNextNear, *parkingNearOf[q.Tables]
		if q.Road != "" {
			next, list = parkingNextRoad, parkingRoad
			if q.Nearest {
				list = parkingCorridor
			}
		}
		var nextErr error
		var rows pgx.Rows
		if q.Road != "" && q.Nearest && q.SitesOnly {
			rows, _ = run(ctx, tx, parkingCorridorSites, q.At.Lat, q.At.Lon, listed, float64(q.RadiusM), parkingKind(q), parkingAmenities(q), q.Road, q.Limit+1, line)
		} else {
			nextRows, _ := run(ctx, tx, next, parkingArgs(q, line, q.At.Lat, q.At.Lon, listed, occupancy, float64(q.RadiusM), now, parkingKind(q), parkingAmenities(q), q.Road)...)
			a.next, nextErr = pgx.CollectOneRow(nextRows, pgx.RowTo[*time.Time])
			stamps := answers.Current().Readings()
			rows, _ = run(ctx, tx, list, append(parkingArgs(q, line, q.At.Lat, q.At.Lon, listed, occupancy, float64(q.RadiusM), q.FreeMin, now, parkingKind(q), parkingAmenities(q), q.Road, q.Limit+1), stamps.Source, stamps.UnchangedMaxS, stamps.StaleS)...)
		}
		var err error
		a.sites, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.Site, error) {
			v, _, err := scanParkingSite(r)
			return v, err
		})
		return a, errors.Join(nextErr, err)
	})
	sites, next = a.sites, a.next
	if len(sites) > q.Limit {
		sites, more = sites[:q.Limit], true
	}
	if next != nil {
		t := next.UTC()
		next = &t
	}
	return sites, more, next, err
}

// scanParkingSite reads a site of a parking list from r's columns after the
// ones read into before; listed is false on a row that holds no site (its id
// is null).
func scanParkingSite(r pgx.CollectableRow, before ...any) (v parking.Site, listed bool, err error) {
	var (
		id          *string
		kind        string
		free, total *int
		percent     *float64
		state       *string
		observed    *time.Time
		family      *string
		has, lacks  []string
		stale       *bool
		unchanged   *time.Time

		opening, address []byte
		shared           placefacts.Columns
	)
	err = r.Scan(append(append(before, &id, &v.Family, &v.Name, &v.Operator, &kind, &v.Location.Lat, &v.Location.Lon, &v.DistanceM,
		&free, &total, &state, &observed, &family, &has, &lacks, &v.StoredKind, &v.ExternalID, &v.ShareAlike, &stale, &v.Road, &v.CapacityTruck, &percent, &unchanged,
		&opening, &address, &v.Facts.CapacityTotal, &v.Facts.CapacityDisabled, &v.Facts.UpdatedAt, &v.Facts.ReadAt), sharedDest(&shared)...)...)
	if id == nil {
		return v, false, err
	}
	v.ID, v.Kind = *id, parking.MapKind(kind)
	v.Amenities = parking.StatedOf(has, lacks)
	v.Facts.ReadFacts(shared, opening, address)
	if state != nil {
		if unchanged != nil {
			t := unchanged.UTC()
			unchanged = &t
		}
		v.Occupancy = &parking.Occupancy{Free: free, Total: total, Percent: percent, State: parking.MapState(*state), ObservedAt: observed.UTC(), Family: *family, Stale: *stale, UnchangedSince: unchanged}
	}
	return v, true, err
}

// placeByID is the open place $1 (a gazetteer id, read on the key) of the
// families $2, or a station of the stop families $3 (the one gazetteer kind
// the place search lists from them, placeHeld), with the platform's kind and
// its point on the surface. $1 may be a place page's slug instead (koeln):
// the Gemeinde whose official key the slug is stored for (place_slugs), as
// the place search names it and the catalogue lists it; place slugs are
// never renamed, so there is no former one to follow.
var placeByID = named("api_place_by_id", `
select g.id::text, g.name, `+placeKind+`, st_y(st_pointonsurface(g.geom::geometry)), st_x(st_pointonsurface(g.geom::geometry)), g.source_id,
       (select s.slug from place_slugs s where s.ags = g.admin_code and `+keyedGemeinde+` and g.part_type is null)
from gazetteer_places g
where g.id = coalesce((select case when $1::text ~ '^[0-9]{1,18}$' then $1::text::bigint end),
                      (select g.id from place_slugs s join gazetteer_places g on g.admin_code = s.ags
                        where s.slug = (select $1::text) and `+keyedGemeinde+` and g.part_type is null
                        order by g.id limit 1))
  and (g.id::text = (select $1::text) or (select $1::text) !~ '^[0-9]{1,18}$')
  and g.closed_at is null and g.geom is not null and (g.source_id = any((select $2::text[])::text[]) or g.kind = 'station' and g.source_id = any((select $3::text[])::text[]))`, "text", "text[]", "text[]")

// Place reads one place of the given families, or a station of the given
// stop families.
func (s *Store) Place(ctx context.Context, id string, families, stops []string) (places.Place, error) {
	out, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.Place, error) {
		rows, _ := run(ctx, tx, placeByID, id, families, stops)
		ps, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (places.Place, error) {
			var (
				v    places.Place
				kind string
			)
			err := r.Scan(&v.ID, &v.Name, &kind, &v.Location.Lat, &v.Location.Lon, &v.Family, &v.Slug)
			v.Kind = places.MapKind(kind)
			return v, err
		})
		var p places.Place
		if len(ps) > 0 {
			p = ps[0]
		}
		return p, err
	})
	if err == nil && out.ID == "" {
		err = places.ErrNotFound
	}
	return out, err
}

// formerPlace is the Gemeinde the place page slug $1 is stored for when the
// gazetteer lists it no more: its newest closed row, and when it was closed;
// a row of nulls when the gazetteer has none at all. Asked only once
// placeByID found no open one.
var formerPlace = named("api_former_place", `
select g.id::text, g.name, `+placeKind+`, st_y(st_pointonsurface(g.geom::geometry)), st_x(st_pointonsurface(g.geom::geometry)), g.source_id, s.slug,
       g.closed_at, g.last_seen_at
from place_slugs s
left join lateral (
  select o.id, o.name, o.kind, o.geom, o.source_id, o.closed_at, o.last_seen_at from gazetteer_places o
  where o.admin_code = s.ags and o.source_id = '`+places.KreisFamily+`' and o.kind = 'city' and o.part_type is null
    and o.closed_at is not null and o.geom is not null
  order by o.closed_at desc, o.id
  limit 1) g on true
where s.slug = $1::text`, "text")

// FormerPlace reads the Gemeinde a place page slug is stored for that the
// gazetteer lists no more, with when it was closed (features.Places); known
// is false for a slug nobody has, and the place has no id when the gazetteer
// holds no row of it.
func (s *Store) FormerPlace(ctx context.Context, slug string) (place places.Place, closed *time.Time, known bool, err error) {
	place, err = ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (places.Place, error) {
		var (
			v                      places.Place
			id, name, kind, family *string
			lat, lon               *float64
		)
		err := runRow(ctx, tx, formerPlace, slug).Scan(&id, &name, &kind, &lat, &lon, &family, &v.Slug, &closed, &v.LastReported)
		if errors.Is(err, pgx.ErrNoRows) {
			return v, nil // a slug nobody has: an answer
		}
		known = err == nil
		if id != nil {
			v.ID, v.Name, v.Kind, v.Location, v.Family = *id, *name, places.MapKind(*kind), geo.Point{Lat: *lat, Lon: *lon}, *family
		}
		return v, err
	})
	return place, closed, known, err
}

// threshold reads a family's stale_after_s: NULL is a family with no fixed
// interval, never stale.
func threshold(staleAfterS *int64) (time.Duration, bool) {
	if staleAfterS == nil {
		return 0, true
	}
	return time.Duration(*staleAfterS) * time.Second, false
}

// chargingNear is the statement of ChargingNear, one for every key and
// shape (#337): the sites within the radius ($4) of the position ($1, $2),
// or, when $14 names a site, that one site, also one closed since $16 (null:
// an open one alone), with when its source last reported it; with $15 each
// kept site carries its place's page slug.
//
// The sites kept are those the site's nearest walk keeps (site 2.6.39):
// nearest first by the walk's own measure, the geography distance operator
// (on the sphere), and sites at one distance by family, then origin key. A
// rounded distance or the joined id would let two sites at one metre, or two
// copies at one coordinate, fall either side of the limit in another order
// than the site's. As the site's read (2.6.39), it keeps the limit's rows
// with every tie of the last distance; only those are ranked. The family
// test is written "is
// true", as the site's (2.6.35): a generic plan of the cached statement may
// not take it as an index condition and read every site of the families
// before the ring. Kept, they are listed by the distance the answer reports,
// then id, as before; the one past the limit ($7, to tell that there are
// more) stays last. Each site carries its address and its plugs as
// published.
//
// The ring and the one site are two branches of near, each with its own
// index path (the ring's index, the site's key), each run only when $14
// asks for it: $14 is read opaque, so its test is a one-time filter of its
// branch in the one generic plan, and the branch not asked is never run.
// The ring tests every site of a city, so its families (familiesOnce's fams)
// are looked up in a hash, where an array was compared name by name (#566).
// The ring is read once (ring), with only what its filters and its order
// need, for both the kept sites and the total in the radius; only the kept
// sites are then read whole, by their key (#337 AC2: on prod 20 ms for
// Berlin's 5 km ring with pages, where reading the ring twice and every
// site of it whole took 32 ms).
// The page slugs (chargingPageSlug), read once a place of the kept sites,
// are read only under $15, the same way; without it the slug is null.
//
//nolint:misspell // materialized is the SQL keyword
func chargingNearRead() stmt {
	// filters are the answer's own filters on a site c: access, operator and
	// a point the filters keep.
	filters := func(c string) string {
		return `($5::text[] is null or ` + c + `.access = any($5))
    and ($11::text is null or coalesce(` + energy.OperatorKeySQL(c+".operator_name") + `, '` + energy.NoOperatorKey + `') = $11)
    and (not $12::boolean or exists (
          select 1 from ` + chargePointRows + ` p
          where p.source_feed = ` + c + `.source_feed and p.raw_site = ` + c + `.origin_key and ` + pointFilter + `))`
	}
	q := chargingHere + `ring as materialized (
  select c.source_feed, c.origin_key, c.access, c.operator_name, c.geom <-> here.g d
  from ` + chargingSiteRows + ` c, here
  where (c.source_feed in (select unnest(fm.f) from fams fm)) is true
    and st_dwithin(c.geom, here.g, $4) and $14::text = ''),
near as (
(
  select c.site_id, c.source_feed source_ref, c.name, c.operator_name, c.access, c.origin_key,
         c.street, c.house_number, c.postcode, c.city, c.source_version, c.geom, c.last_reported, ` + chargingStated("c") + `,
         st_y(c.geom::geometry) lat, st_x(c.geom::geometry) lon,
         round(st_distance(c.geom, (select h.g from here h)))::int dist,
         k.d
  from (select r.source_feed, r.origin_key, r.d
        from ring r
        where ` + filters("r") + `
        order by r.d
        fetch first $7 rows with ties) k
  join ` + chargingSiteRows + ` c on c.source_feed = k.source_feed and c.origin_key = k.origin_key)
  union all
(
  select c.site_id, c.source_feed source_ref, c.name, c.operator_name, c.access, c.origin_key,
         c.street, c.house_number, c.postcode, c.city, c.source_version, c.geom, c.last_reported, ` + chargingStated("c") + `,
         st_y(c.geom::geometry) lat, st_x(c.geom::geometry) lon,
         round(st_distance(c.geom, here.g))::int dist,
         c.geom <-> here.g d
  from ` + chargingSitesWhen("(s.closed_at is null or s.closed_at >= $16)") + ` c, here
  where (c.source_feed = any((` + ruledFamilies("$3") + `)::text[])) is true
    and $14::text <> '' and c.source_feed = any(` + energy.SourcesOfRefSQL("$14::text") + `) and c.origin_key = substr($14, length(split_part($14, ':', 1)) + 2)
    and c.site_id = $14 and $4 >= 0
    and ` + filters("c") + `
  order by c.geom <-> here.g
  fetch first $7 rows with ties)),
` + chargingListed + `total as (
  select case when $14::text = '' then (select count(*)::int from ring r)
         else (select count(*)::int
               from ` + chargingSiteRows + ` c, here
               where (c.source_feed = any((` + ruledFamilies("$3") + `)::text[])) is true
                 and st_dwithin(c.geom, here.g, $4)) end n)
` + chargingWhole
	types := []string{"float8", "float8", "text[]", "float8", "text[]", "float8", "bigint",
		"timestamptz", "text", "float8", "text", "bool", "text[]", "text", "bool", "timestamptz"}
	return named("api_charging_near", opaqued(familiesOnce(q), types...), types...)
}

// The parts chargingNearRead and chargingOfRead are both made of: chargingHere is
// the position and the status sources of each site source, chargingListed the
// sites of near that are listed, with the page slug of each place, and
// chargingWhole reads them whole.
//
//nolint:misspell // materialized is the SQL keyword
var (
	chargingHere = `
with here as (select st_setsrid(st_makepoint($2, $1), 4326)::geography g),
pairs as materialized (
  select r.feed_key status_feed, r.points_from master_feed
  from charging_feed_register r
  where r.role <> 'site' and r.points_from is not null
    and (r.feed_key = any((` + ruledFamilies("$3") + `)::text[])) is true),
`
	chargingListed = `sites as (
  select n.site_id, n.source_ref, n.name, n.operator_name, n.access, n.lat, n.lon, n.dist, n.origin_key,
         n.street, n.house_number, n.postcode, n.city, n.source_version, n.geom, n.last_reported, ` + chargingStated("n") + `,
         row_number() over (order by n.d, n.source_ref, n.origin_key) rn
  from near n
  order by rn
  limit $7),
pages as materialized (
  select k.source_ref, k.lat, k.lon, ` + chargingPageSlug("k") + ` slug
  from (select distinct on (n.source_ref, n.lat, n.lon) n.source_ref, n.lat, n.lon, n.geom, n.origin_key
        from sites n order by n.source_ref, n.lat, n.lon, n.origin_key) k
  where $15::boolean),
`
	chargingWhole = `select s.site_id, s.source_ref, s.name, s.operator_name, s.access, s.lat, s.lon, s.dist,
       p.point_id, p.current_kind, p.power_max_kw::float8, o.availability, o.observed_at, o.source_ref,
       nx.next_at, (select t.n from total t),
       s.street, s.house_number, s.postcode, s.city, g.slug, p.connector_types,
       ` + termsHeld + `, ` + termsSaid + `, s.source_version, o.stated_at, coalesce(p.further_fee, false), p.prices, s.last_reported, ` + chargingStated("s") + `
from sites s
left join pages g on g.source_ref = s.source_ref and g.lat = s.lat and g.lon = s.lon
left join ` + chargePointRows + ` p on p.source_feed = s.source_ref and p.raw_site = s.origin_key and ` + pointFilter + `
` + chargeStatus + `
order by s.rn = $7, s.dist, s.site_id, p.point_id`
)

// chargingOfRead is the charging read of the sites $14 (chargingOf), each whole
// whatever its access or operator, with the points the filters keep: the sites
// the index (energy.Index) chose, by their ids; $4 and $7 bound nothing it does
// not hold.
func chargingOfRead() stmt {
	q := chargingHere + `near as (
  select c.site_id, c.source_feed source_ref, c.name, c.operator_name, c.access, c.origin_key,
         c.street, c.house_number, c.postcode, c.city, c.source_version, c.geom, c.last_reported, ` + chargingStated("c") + `,
         st_y(c.geom::geometry) lat, st_x(c.geom::geometry) lon,
         round(st_distance(c.geom, here.g))::int dist,
         c.geom <-> here.g d
  from unnest($14) w(id)
  join ` + chargingSiteRows + ` c on c.source_feed = any(` + energy.SourcesOfRefSQL("w.id") + `) and c.origin_key = substr(w.id, length(split_part(w.id, ':', 1)) + 2)
  cross join here
  where (c.source_feed = any((` + ruledFamilies("$3") + `)::text[])) is true
    and $4 >= 0 and ($5::text[] is null or c.access = any($5)) and $11::text is null and not $12::boolean and $16::timestamptz is null),
` + chargingListed + `total as (select null::int n)
` + chargingWhole
	types := []string{"float8", "float8", "text[]", "float8", "text[]", "float8", "bigint",
		"timestamptz", "text", "float8", "text", "bool", "text[]", "text[]", "bool", "timestamptz"}
	return named("api_charging_of", opaqued(familiesOnce(q), types...), types...)
}

// chargingStated are the columns of the charging site s for what it states of
// itself. The table has none for a web page, a fee or the date of the statement.
func chargingStated(s string) string {
	return strings.ReplaceAll(`s.opening_hours, s.phone, s.wheelchair, s.payment, s.facts`, "s.", s+".")
}

// chargingSiteRows are the charging sites a read may list: not deleted nor
// closed, with a position, and not withheld (a confidentiality other than
// noRestriction, or a private access). The site's id is its public reference
// (energy.SiteRef).
var chargingSiteRows = chargingSitesWhen("s.closed_at is null")

// chargingSitesWhen are the charging sites a read may list with listed, the
// condition on a site s's closing, in the place of not closed;
// last_reported is when the source last listed one it lists no more.
func chargingSitesWhen(listed string) string {
	return `(
  select ` + energy.SiteRefSQL("s.source_feed", "s.site_id") + ` site_id, s.source_feed, s.site_id origin_key, s.name, s.operator operator_name,
         case when s.access_private then 'restricted' else 'public' end access, s.geom,
         s.street, s.house_number, s.postcode, s.city, s.source_version,
         case when s.closed_at is not null then s.last_seen_at end last_reported, ` + chargingStated("s") + `
  from charging_sites s
  where s.deleted_at is null and ` + listed + ` and s.geom is not null
    and coalesce(s.confidentiality, 'noRestriction') = 'noRestriction' and s.access_private is not true)`
}

// furtherFee is whether a charge point's source publishes a fee above zero beside
// its price per kWh: one a minute, one a charging session, or one for the time
// it is taken (a blocking fee, windowed_fees).
const furtherFee = `(coalesce(price_per_minute > 0, false) or coalesce(price_per_session > 0, false) or coalesce(jsonb_path_exists(extras, '$.windowed_fees[*] ? (@.value > 0)'), false))`

// publishedPrices are a charge point's prices as stored (energy.PublishedPrices):
// a value that is no number, or a date that is none, is not published, and the
// fees come in whatever form they have (energy.FeesOf).
var publishedPrices = `jsonb_build_object('perKwh', ` + publishedNumber("price_per_kwh") + `, 'perMinute', ` + publishedNumber("price_per_minute") + `, 'perSession', ` + publishedNumber("price_per_session") + `, 'taxIncluded', price_tax_included,
           'taxRate', ` + publishedNumber("price_tax_rate") + `, 'currency', price_currency, 'updatedAt', ` + priceDated + `, 'fees', extras -> 'windowed_fees')`

// priceDated is when a charge point's price last changed; null for a time that
// is none.
const priceDated = `case when isfinite(price_last_updated) then price_last_updated end`

// publishedNumber is the numeric column col; null where it holds no number.
func publishedNumber(col string) string { return `nullif(` + col + `, 'NaN')` }

// chargeCurrentKind is the current of a charge point p.
const chargeCurrentKind = `case when p.current_type ~* '^ac' then 'ac' when p.current_type ~* '^dc' then 'dc' when p.current_type is not null then 'other' end`

// chargePointRows are the charge points a read may list, with the
// register's terms: not deleted, of a site, not confidential. The point's id
// is its EVSE id, else its family and key. Its family is its site's, so its
// source rule is the one the site was read under.
var chargePointRows = `(
  select coalesce(p.evse_id, ` + energy.SiteRefSQL("p.source_feed", "p.point_key") + `) point_id, p.provider_point_id, p.source_feed, p.site_id raw_site,
         ` + chargeCurrentKind + ` current_kind,
         ` + publishedNumber("p.max_power_kw") + `::numeric(7,2) power_max_kw, array_remove(p.connector_types, null) connector_types,
         array_remove(array[
           case when p.connector_types && array['iec62196T2COMBO', 'iec62196T2Combo', 'iec62196t2combo', 'combo', 'ccs'] then 'ccs2' end,
           case when p.connector_types && array['iec62196T2', 'iec62196t2', 'type2'] then 'type2' end,
           case when p.connector_types && array['chademo', 'chaDemo', 'CHAdeMO'] then 'chademo' end,
           case when p.connector_types && array['mcs'] then 'mcs' end], null) connectors,
         p.price_per_kwh, p.price_adhoc_zero, ` + priceDated + ` price_updated_at,
         charging_register_opening_hours(p.extras) opening_hours_kind, charging_register_payment_card(p.extras) payment_card,
         charging_register_free_of_charge(p.extras) free_of_charge, charging_register_parking(p.extras) parking_access,
         ` + furtherFee + ` further_fee, ` + publishedPrices + ` prices
  from charging_points p
  where p.deleted_at is null and p.site_id is not null and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction')`

// chargingPageSlug is the page slug of the place of site n (its feed
// source_ref, its provider id origin_key, its geom): the slug assigned to
// the record the place stands for (chargingPlaceRecord).
func chargingPageSlug(n string) string {
	return `(select eps.slug from energy_page_slugs eps
          where eps.kind = 'charging' and eps.source_feed = ` + n + `.source_ref
            and eps.item_id = ` + chargingPlaceRecord(n+".source_ref", n+".geom", n+".origin_key") + `)`
}

// chargingPlaceRecord is the provider id of the record the platform's
// charging page of one feed and coordinate stands for: the least among the
// open, publishable records of feed at geom with an open point; self when
// none is. The records there are read in id order and the first with an
// open point is taken, so a coordinate holding many records reads their
// points only up to that one. The feed and the coordinate are compared as
// one row, so the read starts from the position, never from the feed.
func chargingPlaceRecord(feed, geom, self string) string {
	return `coalesce((
              select c.site_id from (
                select o.source_feed, o.site_id from charging_sites o
                 where st_dwithin(o.geom, ` + geom + `, 1)
                   and (row(o.source_feed, st_x(o.geom::geometry), st_y(o.geom::geometry))
                        = row(` + feed + `, st_x(` + geom + `::geometry), st_y(` + geom + `::geometry))) is true
                   and o.deleted_at is null and o.closed_at is null and o.access_private is not true
                   and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction'
                 order by o.site_id offset 0) c
               where exists (select 1 from charging_points q
                              where q.source_feed = c.source_feed and q.site_id = c.site_id and q.deleted_at is null and q.closed_at is null
                                and coalesce(q.confidentiality, 'noRestriction') = 'noRestriction')
               limit 1), ` + self + `)`
}

// chargingSlugOwner is the record a charging page slug $1 names: the
// record it is assigned to, else the one record of an open site whose page
// key is $2 (a keyed address, its operator or street since renamed; "" for
// none). Two records under one key answer both, and the caller names
// neither. The record answered is its place's (chargingPageSlug's record).
// A retired slug is not read here but by chargingSlugFormer, once this names
// no site.
var chargingSlugOwner = named("api_charging_slug_owner", `
with owner as (
  select c.source_feed, c.item_id from energy_page_slugs c where c.kind = 'charging' and c.slug = $1::text),
keyed as (
  select s.source_feed, s.site_id item_id from charging_sites s
   where not exists (select 1 from owner) and $2::text <> ''
     and `+energy.SiteOfKeySQL("s.source_feed", "s.site_id", "$2::text")+`
     and s.deleted_at is null and s.closed_at is null
   limit 2),
found as (select o.source_feed, o.item_id from owner o union all select k.source_feed, k.item_id from keyed k)
select f.source_feed, coalesce((select `+chargingPlaceRecord("s.source_feed", "s.geom", "s.site_id")+`
                                  from charging_sites s where s.source_feed = f.source_feed and s.site_id = f.item_id), f.item_id)
from found f`, "text", "text")

// chargingSlugFormer is what the charging page slug $1 named or still names,
// one primary-key read each of the slug history and of the present slugs,
// then of its site: its place's record, as chargingSlugOwner answers it, its
// source, since when it is closed, the last address of a closed one, unless
// another page has that address now, and when its source stops answering. A site
// whose row is missing has no record: its closing is when it lost its last
// address, and cannot be told while it still has one (the day an address was
// given or changed is no closing). A site the reads of the families $2 would not
// give open, by its source's rule or its own terms (chargingSiteRows), is no
// row, as a slug nobody had; but one of a source that answers no more at $3 is
// told whatever the families and the rule, its own terms kept.
var chargingSlugFormer = named("api_charging_slug_former", `
with asked as (
  select h.source_feed, h.item_id, 1 rank from energy_page_slug_history h where h.kind = 'charging' and h.slug = $1::text
  union all
  select c.source_feed, c.item_id, 0 from energy_page_slugs c where c.kind = 'charging' and c.slug = $1::text)
select coalesce(`+energy.SiteRefSQL("s.source_feed", chargingPlaceRecord("s.source_feed", "s.geom", "s.site_id"))+`, ''), a.source_feed,
       coalesce(s.closed_at, s.deleted_at, case when s.site_id is null and not exists (
           select 1 from energy_page_slugs c where c.kind = 'charging' and c.source_feed = a.source_feed and c.item_id = a.item_id) then
         (select l.retired_at from energy_page_slug_history l where l.kind = 'charging' and l.source_feed = a.source_feed and l.item_id = a.item_id
           order by l.retired_at desc limit 1) end),
       case when s.closed_at is not null then coalesce(
         (select c.slug from energy_page_slugs c where c.kind = 'charging' and c.source_feed = a.source_feed and c.item_id = a.item_id),
         (select l.slug from energy_page_slug_history l where l.kind = 'charging' and l.source_feed = a.source_feed and l.item_id = a.item_id
             and not exists (select 1 from energy_page_slugs o where o.kind = 'charging' and o.slug = l.slug)
           order by l.retired_at desc, l.slug limit 1)) end,
       r.answers_until
from asked a
left join charging_sites s on s.source_feed = a.source_feed and s.site_id = a.item_id
left join charging_feed_register r on r.feed_key = a.source_feed and r.role = 'site'
where (s.site_id is null or coalesce(s.confidentiality, 'noRestriction') = 'noRestriction' and s.access_private is not true)
  and (a.source_feed = any((select $2::text[])::text[]) and `+sourceRuled("a.source_feed")+` or coalesce(r.answers_until <= (select $3::timestamptz), false))
order by a.rank
limit 1`, "text", "text[]", "timestamptz")

// FormerChargingSite is the charging site slug named or still names,
// closed or not (features.Charging, chargingSlugFormer).
func (s *Store) FormerChargingSite(ctx context.Context, slug string, families []string, at time.Time) (energy.Former, error) {
	if !energy.IsPageSlug(slug) {
		return energy.Former{}, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (energy.Former, error) {
		var v energy.Former
		err := runRow(ctx, tx, chargingSlugFormer, slug, families, at).Scan(&v.ID, &v.Family, &v.ClosedAt, &v.LastSlug, &v.AnswersUntil)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil // a slug nobody had, or not theirs to know: an answer
		}
		return v, err
	})
}

// chargeFamilies is the families $3 that may be shown, as every charging
// read's filters take them; chargeFamiliesOnce is the same array read from
// the statement's fams, matched against the source rules once a statement.
// Each inline match is its own init plan: about 1.5 ms with the 62 families
// of a key, two to four times a read.
var (
	chargeFamilies     = `any((` + ruledFamilies("$3") + `)::text[])`
	chargeFamiliesOnce = `any((select fm.f from fams fm)::text[])`
)

// fromFams has every family filter of q read the statement's fams.
func fromFams(q string) string {
	return strings.ReplaceAll(q, chargeFamilies, chargeFamiliesOnce)
}

// familiesOnce matches the families $3 against their source rules once, in
// a fams of q's own, and has every family filter of q read it.
//
//nolint:misspell // materialized is the SQL keyword
func familiesOnce(q string) string {
	return strings.Replace(fromFams(q), "with here as (",
		"with fams as materialized (select ("+ruledFamiliesOnce("$3")+")::text[] f),\nhere as (", 1)
}

// chargeStatusKeys are the keys a point p's status reports are filed under,
// as the place read matches them (chargingPlacesNear), in the order two
// reports of one instant are told apart: its id under any status source;
// its provider's id under the status source the register pairs with its
// own (the statement's pairs: the source whose points_from is the point's
// source); and its provider's id under the status sources paired with the
// other site sources that hold the same point (tw, chargeStatusTwins). A
// source that reports under the provider's own id, of a point that states
// an EVSE id apart, is matched by the second only. The provider's id is not
// read again where it is the point's id.
const chargeStatusKeys = `(
    select p.point_id match_key, null::text only_feed, 0 ord
    union all
    select p.provider_point_id, pr.status_feed, 1
    from pairs pr
    where pr.master_feed = p.source_feed and p.provider_point_id <> p.point_id
    union all
    select p.provider_point_id, f.status_feed, 2
    from unnest(tw.sources) f(status_feed)) sk`

// chargeStatusTwins are, for a point p whose provider's id is a UUID, the
// status sources the register pairs with the other site sources that hold
// an open point of the same provider's id: the place read's twins
// (uuid_feeds), which give a point its twin's reports. Each paired site
// source is probed by its key and the id (charging_points_provider_point),
// once a point; an id that is no UUID probes none. The id is matched as
// written, on that index, where the place read compares the lower-case
// spelling: on production, 2026-12-22, none of the 2,385 UUIDs held by two
// site sources differs by case between them.
const chargeStatusTwins = `left join lateral (
  select array_agg(distinct pr.status_feed) sources
  from pairs pr
  join charging_points h on h.source_feed = pr.master_feed and h.provider_point_id = p.provider_point_id
  where p.provider_point_id ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
    and pr.master_feed <> p.source_feed
    and h.deleted_at is null and h.closed_at is null and coalesce(h.confidentiality, 'noRestriction') = 'noRestriction') tw on true
`

// chargeStatus is each point's status at $8 with the time its source states
// for it (the publication's, else the record's) and the next report after it,
// over the status sources of the families $3 that may be shown, under each
// of the point's keys (chargeStatusKeys); of two reports of one instant the
// point's own key answers, then the source's name. Under one key no two
// reports share an instant, so the ticks' pick of one key (order by
// o.observed_at desc limit 1) needs no further order: a tick's key is its
// id and its instant (charging_point_status_pkey), whichever source filed
// it, and a newest row is a tick's copy. The newest
// report of each point and source (charging_point_status_newest, kept by the
// ticks' triggers) answers when every allowed one is at or before $8, open
// and still a tick: then it is the report at $8 and there is none after. A
// newest row whose tick the retention dropped (dropping a partition fires no
// trigger) is found by its tick's key, one partition read at run time, not by
// the partitions' lowest bound, which costs a catalogue read on every
// statement. A point with a newest report after $8, a confidential one or
// one without its tick reads its ticks, as before.
var chargeStatus = chargeStatusTwins + `left join lateral (
  select bool_or(n.observed_at > $8 or coalesce(n.confidentiality, 'noRestriction') <> 'noRestriction'
           or not exists (select 1 from charging_point_status t
                          where t.evse_id = n.evse_id and t.observed_at = n.observed_at and t.source_feed = n.source_feed)) ticks
  from ` + chargeStatusKeys + `
  join charging_point_status_newest n on n.evse_id = sk.match_key and (sk.only_feed is null or n.source_feed = sk.only_feed)
  where n.source_feed = any((` + ruledFamilies("$3") + `)::text[])) nw on true
left join lateral (
  select o.availability, o.observed_at, o.stated_at, o.source_ref
  from ` + chargeStatusKeys + `
  cross join lateral (
    select ` + chargeAvailability + ` availability, o.observed_at, coalesce(o.feed_ts, o.last_updated) stated_at, o.source_feed source_ref, sk.ord
    from charging_point_status_newest o
    where not coalesce(nw.ticks, false)
      and o.evse_id = sk.match_key and (sk.only_feed is null or o.source_feed = sk.only_feed)
      and o.source_feed = any((` + ruledFamilies("$3") + `)::text[]) and o.observed_at <= $8
      and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction'
    union all
    (select ` + chargeAvailability + ` availability, o.observed_at, coalesce(o.feed_ts, o.last_updated) stated_at, o.source_feed source_ref, sk.ord
     from charging_point_status o
     where nw.ticks
       and o.evse_id = sk.match_key and (sk.only_feed is null or o.source_feed = sk.only_feed)
       and o.source_feed = any((` + ruledFamilies("$3") + `)::text[]) and o.observed_at <= $8
       and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction'
     order by o.observed_at desc
     limit 1)) o
  order by o.observed_at desc, o.ord, o.source_ref
  limit 1) o on true
left join lateral (
  select min(o.observed_at) next_at
  from ` + chargeStatusKeys + `
  join charging_point_status o on o.evse_id = sk.match_key and (sk.only_feed is null or o.source_feed = sk.only_feed)
  where nw.ticks
    and o.source_feed = any((` + ruledFamilies("$3") + `)::text[]) and o.observed_at > $8
    and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction') nx on true`

// chargeAvailability is a status report's state over charging_point_status
// o, the platform's mapping.
const chargeAvailability = `case when o.status ~* '^available$' then 'available'
              when o.status ~* '^(charging|occupied|blocked)$' then 'occupied'
              when o.status ~* '^reserved$' then 'reserved'
              when o.status ~* '^(out_?of_?order|inoperative|faulted)$' then 'out_of_order'
              when o.status is null or o.status ~* '^unknown$' then 'unknown'
              else 'other' end`

// opaqued rewrites every parameter $n of sql as opaque does, for a named
// statement: each a one-row subquery cast to its type.
func opaqued(sql string, types ...string) string {
	return parameter.ReplaceAllStringFunc(sql, func(p string) string {
		n, _ := strconv.Atoi(p[1:])
		return "((select " + p + "::" + types[n-1] + ")::" + types[n-1] + ")"
	})
}

// chargingNear is the one charging read (chargingNearRead), built once.
var chargingNear = chargingNearRead()

// chargingOf is the charging read of named sites (chargingOfRead), built once.
var chargingOf = chargingOfRead()

// chargingInRadius counts the sites of the families $3 within $4 metres
// of ($2, $1).
var chargingInRadius = named("api_charging_in_radius", `select count(*)::int
from `+chargingSiteRows+` c
where (c.source_feed = any((`+ruledFamilies("(select $3::text[])")+`)::text[])) is true
  and st_dwithin(c.geom, st_setsrid(st_makepoint((select $2::float8), (select $1::float8)), 4326)::geography, (select $4::float8))`,
	"float8", "float8", "text[]", "float8")
