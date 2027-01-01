package store

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// The rule of an OpenStreetMap car park o in SQL, written once from the
// domain's own lists (parking.OSMAccessValues, parking.OSMNameRules) for every
// statement that lists car parks. A list is cut in the database, so its order,
// the usable ones first, must be known there; the words of the answer are the
// domain's (parking.RuleOf), read from the same lists.

// osmAccessWords are the values of o's access tag, folded, none empty.
const osmAccessWords = `array_remove(array(select lower(btrim(v)) from unnest(string_to_array(o.access, ';')) v), '')`

// osmParkingNamed is whether the name of o holds a stem of any rule: the rules'
// own patterns look around a word, which costs more than all else of a list, and
// nine names in ten have none.
var osmParkingNamed = func() string {
	var stems []string
	for _, r := range parking.OSMNameRules {
		stems = append(stems, r.Stems()...)
	}
	return osmNameHolds(osmStems(stems))
}()

// osmNameHolds is whether the name of o holds one of stems (osmStems), in any case. It is no
// regular expression: PostgreSQL compiles one of these anew for nearly every
// statement (a connection keeps the last 32 it used), which took several times as
// long as all else of a list.
func osmNameHolds(stems string) string { return `lower(o.name) like any(` + stems + `)` }

// osmStems are stems as the patterns osmNameHolds takes.
func osmStems(stems []string) string {
	like := make([]string, len(stems))
	for i, w := range stems {
		like[i] = "%" + w + "%"
	}
	return sqlText(`{`+strings.Join(like, ",")+`}`) + `::text[]`
}

// osmParkingClosed is whether a visitor's car may not park on o: the values its
// access tag states, the unread ones apart, all keep it out, or its name says
// so (parking.RuleOf).
var osmParkingClosed = func() string {
	values := func(closed bool) string {
		var values []string
		for _, v := range slices.Sorted(maps.Keys(parking.OSMAccessValues)) {
			if parking.OSMAccessValues[v].Closed == closed {
				values = append(values, sqlText(v))
			}
		}
		return `array[` + strings.Join(values, ", ") + `]::text[]`
	}
	stated := func(closed bool) string { return osmAccessWords + ` && ` + values(closed) }
	// n.m are the numbers of the rules the name matches.
	named := func(keep func(parking.OSMNameRule) bool) string {
		var numbers []string
		for i, r := range parking.OSMNameRules {
			if keep(r) {
				numbers = append(numbers, strconv.Itoa(i+1))
			}
		}
		return `n.m && '{` + strings.Join(numbers, ",") + `}'::int[]`
	}
	group := named(func(r parking.OSMNameRule) bool { return r.Who != "" && !r.Opens() && r.Who != parking.WhoPrivate })
	private := named(func(r parking.OSMNameRule) bool { return r.Who == parking.WhoPrivate })
	visitors := named(func(r parking.OSMNameRule) bool { return r.Who != "" && r.Opens() })
	vehicle := named(func(r parking.OSMNameRule) bool { return r.Vehicle != "" && !r.Opens() })
	car := named(func(r parking.OSMNameRule) bool { return r.Vehicle != "" && r.Opens() })
	// Most car parks have no name and one value or none, which needs no reading.
	return `case when o.name is null and (o.access is null or o.access = any(` + values(false) + `)) then false
    when o.name is null and o.access = any(` + values(true) + `) then true
    else coalesce((` + stated(true) + ` and not ` + stated(false) + `)
    or (select ((` + group + ` or (not (` + stated(true) + ` or ` + stated(false) + `) and ` + private + `)) and not ` + visitors + `)
      or (` + vehicle + ` and not ` + car + `) from (select ` + osmParkingNames + ` m offset 0) n), false) end`
}()

// osmParkingNames are the numbers of the parking.OSMNameRules the name of o
// matches. A rule's pattern is matched, and so compiled, only for a name that
// holds a stem of it.
var osmParkingNames = func() string {
	rows := make([]string, len(parking.OSMNameRules))
	for i, r := range parking.OSMNameRules {
		rows[i] = `(` + strconv.Itoa(i+1) + `, ` + osmStems(r.Stems()) + `, ` + sqlText(r.Pattern) + `)`
	}
	return `case when ` + osmParkingNamed + ` then array(select r.n from (values ` + strings.Join(rows, ", ") + `) r(n, s, p) where case when ` + osmNameHolds(`r.s`) + ` then o.name ~* r.p else false end order by r.n)::int[] else '{}' end`
}()

// osmRuleOf are the columns a car park's rule is read from (osmRule), for the
// place of interest p of a list that names places of every kind: its access
// tag, the numbers of the words its name matches, and whether a visitor's car
// may not park there; all null for a place that is no car park.
var osmRuleOf = func() string {
	of := func(expr string) string {
		return `case when p.category = 'amenity' and p.category_value = 'parking' then (select ` + expr + ` from (select p.access, p.name) o) end`
	}
	return of(`o.access`) + `,
       ` + of(osmParkingNames) + `,
       ` + of(osmParkingClosed)
}()

// osmRule is what osmRuleOf's columns scan into.
type osmRule struct {
	access *string
	names  []int
	closed *bool
}

// rule is the car park's rule; nil for a place that is no car park.
func (r osmRule) rule() *parking.Rule {
	if r.closed == nil {
		return nil
	}
	v := parking.RuleOf(r.access, r.names, *r.closed)
	return &v
}

// sqlText is s as a text literal.
func sqlText(s string) string { return `'` + strings.ReplaceAll(s, `'`, `''`) + `'` }
