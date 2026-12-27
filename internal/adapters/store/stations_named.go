package store

// stationWords are the parameters a name search holds its asked name in: the
// folded text, its spellings (stationSpellingsOf), and the operators' forms
// of both, as folds and as the names' first words, in pairs
// (transit.OperatorForms). registered is how a name of DB's register, folded
// ($name), answers one spelling x.
type stationWords struct{ fold, spellings, prefixed, prefixes, registered string }

// The words of a search by name alone, and of one in a town the text names,
// where a register name ends with the station's word ("hbf") behind the
// town's own.
var (
	searchWords = stationWords{fold: "$4", spellings: "$10", prefixed: "$11", prefixes: "$12", registered: "r.fold = x"}
	townWords   = stationWords{fold: "$2", spellings: "$3", prefixed: "$6", prefixes: "$7", registered: "r.fold like '%' || x"}
)

// is is a stop place s whose name is the text or one of its spellings, or
// that behind the letters an operator puts before it: "Potsdam Hbf" is "S
// Potsdam Hauptbahnhof", not "Potsdam, Hauptbahnhof/Friedrich-Engels-Str.",
// whose name only starts with it (#598).
func (w stationWords) is() string {
	return `(s.search_fold = ` + w.fold + `::text or s.search_fold = any(` + w.spellings + `::text[]) or ` + w.behindPrefix("s.search_fold = p.f") + `)`
}

// starts is one whose name starts with the text or a spelling of it, behind
// an operator's letters or not. The folds are what the index reads; the
// name's first word tells "S Essen" from "Sessenhausen".
func (w stationWords) starts() string {
	return `(s.search_fold like ` + w.fold + `::text || '%' or s.search_fold like any(array(select x || '%' from unnest(` + w.spellings + `::text[]) x))
       or s.search_fold like any(array(select x || '%' from unnest(` + w.prefixed + `::text[]) x)) and ` + w.behindPrefix("s.search_fold like p.f || '%'") + `)`
}

func (w stationWords) behindPrefix(fold string) string {
	return `exists (select 1 from unnest(` + w.prefixed + `::text[], ` + w.prefixes + `::text[]) p(f, n) where ` + fold + ` and starts_with(s.name, p.n))`
}

// holds is one whose name holds the text or a spelling of it anywhere:
// "Berlin Hbf" finds "S+U Berlin Hauptbahnhof", the timetable's name of the
// station, as the platform's station search does (#526).
func (w stationWords) holds() string {
	return `(s.search_fold like '%' || ` + w.fold + `::text || '%' or s.search_fold like any(array(select '%' || x || '%' from unnest(` + w.spellings + `::text[]) x)))`
}

// isRegistered is a stop place s DB's station register names with a
// main-station spelling asked: the stop its record is filed under is that
// main station, however the timetable writes it. The register's name is
// folded only where it says main station (some 130 records), and none is
// read for a text without such a spelling.
func (w stationWords) isRegistered() string {
	return `s.stop_place_id = any(array(
    select (r.feed || ':'::text) || r.ifopt
      from (select f2.gtfs_feed_key feed, x.ifopt, contract_search_fold(x.name) fold
              from db_stations x cross join feeds f2
             where cardinality(` + w.spellings + `::text[]) > 0 and x.closed_at is null and x.eva_no is not null and x.ifopt is not null
               and x.name ~* '(hbf|hauptbahnhof)' offset 0) r
     where exists (select 1 from unnest(` + w.spellings + `::text[]) x where ` + w.registered + `)))`
}

// namedPage is the page of the stations a name finds, by how well their names
// fit it: the ones of that name (is, isRegistered), the ones that start with
// it, the ones that hold it. Within each fit the ones something leaves from
// in the loaded timetable come first (stationServed), so a stop without a
// departure never stands before one that has some and fits as well (#598);
// then they go by name. keysOf reads the stations' keys under a filter, with
// more columns; limit is the page's.
//
// Each fit is read only while those before it leave the page short, and of
// each only as many stations are looked at as the page needs, in the names'
// order: "Berlin" is held by about 21 000 stop places and starts about 1 000,
// and reading and sorting all of them took 0.6 to 1.1 s a search on prod
// (2026-11-24). Every stop of the last name a fit reaches is kept (with
// ties), as keyed keeps them, for keyedPage orders the stops of one name.
//
// The stations of the name itself are all read, for only their full rows
// order them: DB's station first ("Leipzig Hbf" before "Leipzig,
// Hauptbahnhof"), then one filed under a DHID.
//
//nolint:misspell // materialized is the SQL keyword
func namedPage(keysOf func(match, cols string) string, w stationWords, limit string) string {
	served := stationServed("k.stop_place_id")
	left := limit + "::bigint - (select count(*) from named)"
	// fit is the CTE name: the stations of src under where that still fit
	// the page.
	fit := func(name, src, where string) string {
		out := `,
` + name + ` as (select k.stop_place_id, k.name, k.dist
  from (select i.stop_place_id, i.name, i.dist from ` + src + ` i order by i.dist, i.name, i.stop_place_id offset 0) k
  where not exists (select 1 from named n where n.stop_place_id = k.stop_place_id) and ` + ownStation("k.stop_place_id") + ` and ` + where + `
  order by k.dist, k.name fetch first (greatest(` + left + `, 0)) rows with ties)`
		left += " - (select count(*) from " + name + ")"
		return out
	}
	body := `
registered as materialized (` + keysOf("\n  and "+w.isRegistered(), "") + `),
starting as materialized (` + keysOf("\n  and "+w.starts(), ",\n       "+w.is()+" x") + `),
named as materialized (select k.stop_place_id, k.name, k.dist, ` + served + ` served
  from (select r.stop_place_id, r.name, r.dist from registered r
        union select s.stop_place_id, s.name, s.dist from starting s where s.x) k
  where ` + ownStation("k.stop_place_id") + `)` +
		fit("begun", "starting", served) + fit("begun_idle", "starting", "not "+served)
	body += `,
holding as materialized (` + keysOf("\n  and "+left+" > 0\n  and "+w.holds()+
		"\n  and not exists (select 1 from starting f where f.stop_place_id = s.stop_place_id)", "") + `)` +
		fit("held", "holding", served) + fit("held_idle", "holding", "not "+served)
	return body + `,
arms as (select 0 o, not n.served idle, n.stop_place_id, n.name, n.dist from named n
         union all select 1, false, b.stop_place_id, b.name, b.dist from begun b
         union all select 1, true, b.stop_place_id, b.name, b.dist from begun_idle b
         union all select 2, false, h.stop_place_id, h.name, h.dist from held h
         union all select 2, true, h.stop_place_id, h.name, h.dist from held_idle h)
` + keyedPage("arms", "k.o, k.idle, k.dist, (k.o = 0 and p.eva_no is null), (k.o = 0 and p.national_stop_code is null), k.name",
		"(p.eva_no is null), (p.national_stop_code is null)", limit)
}
