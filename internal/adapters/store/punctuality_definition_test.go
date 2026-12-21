package store

import (
	"fmt"
	"strings"
)

// The area punctuality statements the API ran before #507, each call
// re-counting the area's Land's delays of the window: the definition the
// snapshot (domains.transit_punctuality, areaPunctualitySnapshot) is
// computed by, kept here as the reference the parity test compares the
// snapshot's rows with at their instant (TestTheSnapshotAnswersAsTheDefinitionAtItsInstant).

// areaPunctuality reads the punctuality of the area $1, of the families $2,
// from the Land of the area alone (areaBound).
var areaPunctuality = opaque(`select p.area_level, p.area_code, p.area_name, p.trips_observed, p.trips_late, p.trips_skipped_stop, p.trips_untimed,
       p.median_worst_delay_s, p.stops_seen, p.observed_at, p.source_ref
from (`+areaBound(relTransitPunctuality)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")

// areaPunctualityPrevious reads the trips observed and late of the area $1,
// of the families $2, over the window before the one areaPunctuality reads
// (previousWindow), from the same reports: the trend's earlier count.
var areaPunctualityPrevious = opaque(`select p.trips_observed, p.trips_late
from (`+strings.Replace(areaBound(relTransitPunctuality), punctualityOfArea, previousWindow(punctualityOfArea), 1)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")

// areaPunctualityOfKreis and areaPunctualityPreviousOfKreis are
// areaPunctuality and areaPunctualityPrevious for an area that is a Kreis or
// a kreisfreie Stadt (a five-digit key), its Land's delays narrowed to the
// trips that call in it (kreisOfArea).
var (
	areaPunctualityOfKreis = opaque(`select p.area_level, p.area_code, p.area_name, p.trips_observed, p.trips_late, p.trips_skipped_stop, p.trips_untimed,
       p.median_worst_delay_s, p.stops_seen, p.observed_at, p.source_ref
from (`+strings.Replace(areaBound(relTransitPunctuality), punctualityOfArea, kreisOfArea(punctualityOfArea), 1)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")
	areaPunctualityPreviousOfKreis = opaque(`select p.trips_observed, p.trips_late
from (`+strings.Replace(areaBound(relTransitPunctuality), punctualityOfArea, kreisOfArea(previousWindow(punctualityOfArea)), 1)+`) p
where p.area_code = $1 and p.source_ref = any($2) and `+permitted("p")+`
order by p.area_level
limit 1`, "text", "text[]")
)

// punctualityOf is the punctuality statement, current or previous window,
// for the area: the Kreis twin for a five-digit key.
func punctualityOf(area string, previous bool) string {
	switch kreis := len(area) == 5; {
	case kreis && previous:
		return areaPunctualityPreviousOfKreis
	case kreis:
		return areaPunctualityOfKreis
	case previous:
		return areaPunctualityPrevious
	default:
		return areaPunctuality
	}
}

// kreisOfArea narrows the area-bound punctuality definition def to the
// Kreis $1 (a five-digit key): the Land's delays are read only for the trips
// with a delay in the Kreis, under the same filters and window, and the
// city and district names only for its key. A Kreis's row counts its
// trips' delays in the Kreis, each trip's whole-trip figures (t: untimed)
// over the trip's every delay in the Land, and its own stops, all of which
// the narrowing keeps, so it is the same row;
// the Land's and the other Kreise's rows, which the narrowing changes, are
// never the answer for a five-digit area. The whole Land was read for one
// Kreis: 38 622 delays of Bayern for München, 209 ms; narrowed, 60 ms, and
// 4.7 s to 0.9 s over 43 Kreise with the same rows (prod, 2026-12-17). It
// panics at init when def no longer reads its delays, or its names, once,
// so the narrowing is never dropped quietly.
func kreisOfArea(def string) string {
	const (
		delays = " d0\n                          WHERE "
		end    = "\n                        ), tk AS ("
		land   = ", 2) = l.land AND "
	)
	if strings.Count(def, delays) != 1 || !strings.Contains(def[:strings.Index(def, delays)], "FROM ") {
		panic("store: the punctuality definition does not read its delays once: the Kreis has no place")
	}
	head := def[:strings.Index(def, delays)]
	table := head[strings.LastIndex(head, "FROM ")+len("FROM "):]
	from := "FROM " + table + delays
	where := def[strings.Index(def, from)+len(from):]
	where = where[:max(strings.Index(where, end), 0)]
	if strings.Count(where, land) != 1 {
		panic("store: the punctuality definition's delays are not bound to the Land once: the Kreis has no place")
	}
	trips := strings.ReplaceAll(strings.Replace(where, land, ", 5) = $1::text AND ", 1), "d0.", "d1.")
	def = strings.Replace(def, from+where, from+where+"\n AND d0.trip_id IN (SELECT d1.trip_id FROM "+table+" d1 WHERE "+trips+")", 1)
	for _, names := range [][2]string{
		{"g.admin_code ~ '^[0-9]{5}000$'::text\n", "g.admin_code ~ '^[0-9]{5}000$'::text AND g.admin_code = $1::text || '000'\n"},
		{"g.admin_code ~ '^[0-9]{5}$'::text\n", "g.admin_code ~ '^[0-9]{5}$'::text AND g.admin_code = $1::text\n"},
	} {
		if strings.Count(def, names[0]) != 1 {
			panic("store: the punctuality definition does not read its city and district names once: the Kreis has no place")
		}
		def = strings.Replace(def, names[0], names[1], 1)
	}
	return def
}

// previousWindow is the punctuality definition def over the 30 minutes
// before its own (now less 60 to now less 30 minutes); it panics at init
// when def no longer reads its window once, so the shift is never dropped
// quietly.
func previousWindow(def string) string {
	const window = "d0.observed_at >= (now() - '00:30:00'::interval) AND d0.observed_at <= now()"
	if n := strings.Count(def, window); n != 1 {
		panic(fmt.Sprintf("store: the punctuality definition reads its window %d times, not once: the previous window has no place", n))
	}
	return strings.Replace(def, window, "d0.observed_at >= (now() - '01:00:00'::interval) AND d0.observed_at < (now() - '00:30:00'::interval)", 1)
}
