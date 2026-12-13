package energy

import "slices"

// PowerBands are the power bands a point can be asked for, as the
// platform's charging filter names them: ac up to ACMaxKw, mid above it and
// under 50 kW, fast from 50 and under 150 kW, hpc from 150 kW.
var PowerBands = []string{"ac", "mid", "fast", "hpc"}

// ACMaxKw is the top of the ac band, in kW: the 22 kW class as operators
// publish it (22.08 to 22.2 kW), the platform's AC_MAX_KW.
const ACMaxKw = 22.2

// PlugSpellings are the stored spellings of each plug a point can be asked
// for (Connectors), the platform's CONNECTOR_FEED_VALUES: nothing else is
// read as that plug.
var PlugSpellings = map[string][]string{
	"ccs2":    {"iec62196T2COMBO", "iec62196T2Combo", "iec62196t2combo", "combo", "ccs"},
	"type2":   {"iec62196T2", "iec62196t2", "type2"},
	"chademo": {"chademo", "chaDemo", "CHAdeMO"},
	"mcs":     {"mcs"},
}

// Plugs are the plugs of PlugSpellings in the order the platform's filter
// bar offers them.
var Plugs = []string{"ccs2", "type2", "chademo", "mcs"}

// PlugsOf is the plugs (Plugs, PlugSpellings) a record's points publish,
// in Plugs' order; empty, never nil, when none does.
func PlugsOf(r PlaceRecord) []string {
	out := []string{}
	for _, c := range Plugs {
		if slices.ContainsFunc(r.Points, func(p PlacePoint) bool {
			return slices.ContainsFunc(p.ConnectorTypes, func(v string) bool { return slices.Contains(PlugSpellings[c], v) })
		}) {
			out = append(out, c)
		}
	}
	return out
}

// PowerBandOf is the band of a point's power (PowerBands); "" for none or
// zero, which is in no band.
func PowerBandOf(kw *float64) string {
	switch {
	case kw == nil || *kw <= 0:
		return ""
	case *kw <= ACMaxKw:
		return "ac"
	case *kw < 50:
		return "mid"
	case *kw < 150:
		return "fast"
	}
	return "hpc"
}

// HeldFilter is the platform's charging filter over site records already
// read, as the motorway page filters the chargers it holds: values are
// OR'ed within a group and the groups AND'ed, except Terms, each its own
// condition. The operator belongs to the site; bands, plugs and terms must
// hold on one point.
type HeldFilter struct {
	// Operators are operator keys (OperatorKey, NoOperatorKey for a site
	// whose operator names no brand); empty keeps every site.
	Operators []string
	// Bands are power bands (PowerBands); empty keeps every power.
	Bands []string
	// Plugs are plugs (Connectors); empty keeps every plug.
	Plugs []string
	// Terms are terms (Terms), every one stated true on the point; empty
	// asks none.
	Terms []string
	// FreeNow keeps the sites with a point reported free now.
	FreeNow bool
}

// Asked reports whether any condition is set.
func (f HeldFilter) Asked() bool {
	return len(f.Operators)+len(f.Bands)+len(f.Plugs)+len(f.Terms) > 0 || f.FreeNow
}

// RecordOperatorKey is the operator key of a record's site: NoOperatorKey
// when it states no operator or one that names no brand.
func RecordOperatorKey(r PlaceRecord) string {
	if r.Operator != nil {
		if k, ok := OperatorKey(*r.Operator); ok {
			return k
		}
	}
	return NoOperatorKey
}

// Within is the filter as it may be applied over recs, the platform's
// chargingOptionsOf: an operator, band, plug or term no record holds is
// dropped, so a value the corridor does not offer leaves the list
// unfiltered by it, never empty. FreeNow is kept as asked.
func (f HeldFilter) Within(recs []PlaceRecord) HeldFilter {
	ops, bands, plugs, terms := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range recs {
		ops[RecordOperatorKey(r)] = true
		for _, p := range r.Points {
			if b := PowerBandOf(p.MaxPowerKw); b != "" {
				bands[b] = true
			}
			for c, spellings := range PlugSpellings {
				if slices.ContainsFunc(p.ConnectorTypes, func(v string) bool { return slices.Contains(spellings, v) }) {
					plugs[c] = true
				}
			}
			for _, t := range p.Terms {
				terms[t] = true
			}
		}
	}
	keep := func(asked []string, held map[string]bool) []string {
		return slices.DeleteFunc(slices.Clone(asked), func(v string) bool { return !held[v] })
	}
	return HeldFilter{Operators: keep(f.Operators, ops), Bands: keep(f.Bands, bands), Plugs: keep(f.Plugs, plugs), Terms: keep(f.Terms, terms), FreeNow: f.FreeNow}
}

// pointMatches reports whether one point holds every point-level condition.
func (f HeldFilter) pointMatches(p PlacePoint) bool {
	for _, t := range f.Terms {
		if !slices.Contains(p.Terms, t) {
			return false
		}
	}
	if len(f.Bands) > 0 && !slices.Contains(f.Bands, PowerBandOf(p.MaxPowerKw)) {
		return false
	}
	if len(f.Plugs) > 0 {
		return slices.ContainsFunc(f.Plugs, func(c string) bool {
			return slices.ContainsFunc(p.ConnectorTypes, func(v string) bool { return slices.Contains(PlugSpellings[c], v) })
		})
	}
	return true
}

// Site is a record under the filter, the platform's siteUnderFilter: the
// record with only its matching points, or false when its operator does not
// pass or no point holds every point-level condition. FreeNow is judged
// after, over the points kept.
func (f HeldFilter) Site(r PlaceRecord) (PlaceRecord, bool) {
	if len(f.Operators) > 0 && !slices.Contains(f.Operators, RecordOperatorKey(r)) {
		return PlaceRecord{}, false
	}
	if len(f.Bands)+len(f.Plugs)+len(f.Terms) == 0 {
		return r, true
	}
	var kept []PlacePoint
	for _, p := range r.Points {
		if f.pointMatches(p) {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return PlaceRecord{}, false
	}
	r.Points = kept
	return r, true
}
