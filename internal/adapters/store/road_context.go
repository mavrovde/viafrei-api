package store

import (
	"cmp"
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// trafficCamerasNear reads the open public traffic cameras within $3 m of
// ($1, $2), of the families $5 whose source was checked within three of its
// cadences before $6 (or is paused with its rows held), nearest first, at
// most $4; the last column counts every one in the radius.
var trafficCamerasNear = named("api_traffic_cameras_near", `
select c.camera_id, c.source_feed, c.location_label, st_y(c.geom), st_x(c.geom), round(st_distance(c.geom::geography, `+atPoint+`))::int as metres,
       c.last_seen_at, c.provider_updated_at, (select greatest(c.last_seen_at, k.checked_at) from feed_checks k where k.feed_key = c.source_feed) as read_at, (count(*) over ())::int
  from hh_cameras c
 where c.closed_at is null
   and c.source_feed = any((`+openFamilies("(select $5::text[])")+`)::text[])
   and st_dwithin(c.geom::geography, `+atPoint+`, (select $3::float8))
   and exists (select 1 from feed_checks k
                where k.feed_key = c.source_feed
                  and (k.checked_at > (select $6::timestamptz) - make_interval(secs => 3 * coalesce(k.cadence_s, 86400)) or (k.paused and k.checked_at is not null)))
 order by metres, c.camera_id
 limit (select $4::bigint)`, "float8", "float8", "float8", "bigint", "text[]", "timestamptz")

// roadContextNamed is roadContextNear with, at the end, the count of the
// kind's entries by name (0 for a kind whose rule names none), and that count by variant: a street or route
// published in many parts is one of them. $12 is the street asked
// (streetAsked): then the entries whose name, or a part of it between slashes,
// commas, dashes or brackets, is that street, and the counts of those.
var roadContextNamed = named("api_road_context_near", roadContextSQL(", x.named, x.named_variants", `,
           case when k.one_per_name then (select count(*)::int from d) else 0 end as named,
           (select jsonb_object_agg(v.variant, v.n) from (select d.variant, count(*)::int as n from d where d.variant is not null group by d.variant) v) as named_variants`, `
         and ((select $12::text) = '' or exists (select from regexp_split_to_table(w.name, '[/,(]| - ') part where `+streetFoldOf("part")+` = (select $12::text)))`),
	append(slices.Clone(roadContextTypes), "text")...)

// streetFoldOf is places.StreetFold of the text expr: lower case, no
// diacritic, "str" at a word's end written out, letters and digits alone.
func streetFoldOf(expr string) string {
	return `regexp_replace(regexp_replace(regexp_replace(normalize(replace(lower(` + expr + `), 'ß', 'ss'), NFD), '[\u0300-\u036f]', '', 'g'), 'str(?![[:alnum:]])', 'strasse', 'g'), '[^[:alnum:]]', '', 'g')` //nolint:misspell // the SQL function
}

// streetAsked is the asked street as streetFoldOf writes one: empty when none
// is asked, and one no street is written as when it holds no letter.
func streetAsked(street string) string {
	if street == "" {
		return ""
	}
	return cmp.Or(places.StreetFold(street), "-")
}

// contextNearRules are the rules of q as the context statement takes them.
func contextNearRules(q roads.ContextQuery) []parking.ContextRule {
	out := make([]parking.ContextRule, len(q.Rules))
	for i, r := range q.Rules {
		out[i] = parking.ContextRule{Kind: r.Kind, RadiusM: r.RadiusM, Limit: q.Limit, OnePerName: r.OnePerName}
		if r.Limit > 0 {
			out[i].Limit = r.Limit
		}
		// no variant is "": it comes first nowhere; null is the entries that have none
		if r.Prefer != "" || r.Nearest {
			out[i].Prefer = &r.Prefer
		}
	}
	return out
}

// RoadContext reads the road context and the traffic cameras q asks for
// (features.RoadContext), in one snapshot unless the road context is held or
// read by another request (placeReads). A kind counted by name (CountNamed)
// has its streets or routes as its total, any other each of its entries.
func (s *Store) RoadContext(ctx context.Context, q roads.ContextQuery, families []string) (roads.ContextNear, error) {
	h := s.askContext(ctx, roadContextNamed.Name, []any{q.At, q.Rules, q.Limit, streetAsked(q.Street)}, families, q.Now)
	// As ParkingAround: what this request reads itself comes before any wait.
	out, err := s.contextNow(ctx, q, families, h, q.CameraM > 0)
	if err != nil {
		return roads.ContextNear{}, err
	}
	if err = h.wait(ctx, s); err != nil {
		return roads.ContextNear{}, err
	}
	if _, err = s.contextNow(ctx, q, families, h, false); err != nil {
		return roads.ContextNear{}, err
	}
	for _, r := range h.got() {
		out.Rows = append(out.Rows, roads.ContextEntry{Kind: r.Kind, Family: r.Family, ID: r.ID, Variant: r.Variant, Name: r.Name, Ref: r.Ref,
			Detail: r.Detail, Facts: r.Facts, At: r.At, DistanceM: r.DistanceM, SeenAt: r.LastSeenAt, ProviderUpdatedAt: r.ProviderUpdatedAt, ReadAt: r.ReadAt, Total: r.Total, Variants: r.Variants})
	}
	return out, nil
}

// contextNow reads what is left to read of q in one snapshot, nothing when
// nothing is: h's rows, which it takes, and with cameras the traffic cameras,
// which it answers.
func (s *Store) contextNow(ctx context.Context, q roads.ContextQuery, families []string, h *heldAsk[parking.ContextRow], cameras bool) (roads.ContextNear, error) {
	entries := h.toRead()
	if !entries && !cameras {
		return roads.ContextNear{}, nil
	}
	type both struct {
		rows []parking.ContextRow
		near roads.ContextNear
	}
	got, err := inFlights(ctx, s, h.end, func(ctx context.Context, tx pgx.Tx) (out both, err error) {
		if entries {
			if out.rows, err = h.read(func() ([]parking.ContextRow, error) { return readContextNamed(ctx, tx, q, families) }); err != nil {
				return out, err
			}
		}
		if !cameras {
			return out, nil
		}
		rows, _ := run(ctx, tx, trafficCamerasNear, q.At.Lon, q.At.Lat, q.CameraM, q.Limit, families, q.Now)
		out.near.Cameras, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.TrafficCamera, error) {
			var v roads.TrafficCamera
			err := r.Scan(&v.ID, &v.Family, &v.Label, &v.At.Lat, &v.At.Lon, &v.DistanceM, &v.SeenAt, &v.ProviderUpdatedAt, &v.ReadAt, &out.near.CamerasTotal)
			v.SeenAt = v.SeenAt.UTC()
			return v, err
		})
		return out, err
	})
	if err == nil && entries {
		h.take(got.rows)
	}
	return got.near, err
}

// readContextNamed reads the road context q asks for.
func readContextNamed(ctx context.Context, tx pgx.Tx, q roads.ContextQuery, families []string) ([]parking.ContextRow, error) {
	byName := map[string]bool{}
	for _, r := range q.Rules {
		byName[r.Kind] = r.CountNamed
	}
	rows, _ := run(ctx, tx, roadContextNamed, append(contextArgs(q.At, q.Now, contextNearRules(q), families), streetAsked(q.Street))...)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.ContextRow, error) {
		var (
			total    int
			variants map[string]int
		)
		v, err := contextRowWith(r, &total, &variants)
		if byName[v.Kind] {
			v.Total, v.Variants = total, variants
		}
		return v, err
	})
}
