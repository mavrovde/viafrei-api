package roads

import (
	"slices"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// LorryAlongM is how far from a point of a motorway's line a lorry row of
// an ODbL network is on the motorway (its carriageway and its junctions,
// not the town behind it); LorryAlongItems and LorryAlongSections bound how
// many restrictions and priority sections one network lists along one
// motorway (the first along the road; the counts are never taken from the
// lists). The platform's motorway page's.
const (
	LorryAlongM        = 100
	LorryAlongItems    = 300
	LorryAlongSections = 3000
)

// LorryNetwork is one of the two ODbL lorry databases the motorway page
// lists along a motorway, each in a block of its own: its key and the
// publisher the block names.
type LorryNetwork struct{ Key, Publisher string }

// LorryNetworks are the keys of the two ODbL lorry databases, in the page's
// order: SEVAS (NRW), then the priority network of Frankfurt RheinMain. One
// statement reads each; an ODbL database is never joined to another.
var LorryNetworks = []string{"sevas", "ivm"}

// LorryODbLFamilies are the sources whose rows in one of these networks are
// an ODbL 1.0 derived database (their geometry is OpenStreetMap's), by rank:
// those that name the database the licence asks to name. A network's layer
// that names none is no part of the database, and is not among them.
func LorryODbLFamilies() []string {
	kinds := make([]string, len(LorryNetworks))
	for i, k := range LorryNetworks {
		kinds[i] = access.RowsLorry + k
	}
	return slices.DeleteFunc(answers.Current().Having(kinds...), func(f string) bool { return answers.Of(f).DatabaseName == "" })
}

// LorryODbLDatabases are the ODbL databases among the credited families, by
// name, in the order of their rank.
func LorryODbLDatabases(credited []string) []string {
	out := []string{}
	for _, k := range LorryODbLFamilies() {
		if slices.Contains(credited, k) {
			out = append(out, answers.Of(k).DatabaseName)
		}
	}
	return out
}

// lorryPublishers are the publishers of families, each once.
func lorryPublishers(families []string) string {
	var out []string
	for _, f := range families {
		if n := answers.Of(f).PublisherName; n != "" {
			out = appendOnce(out, n)
		}
	}
	return strings.Join(out, ", ")
}

// LorryKindCount is how many distinct restrictions of one kind a network
// holds on or at the motorway.
type LorryKindCount struct {
	Kind string `json:"kind"`
	N    int    `json:"n"`
}

// LorryPriorityCount is one family's priority sections of one category on
// the motorway and the distinct routes they belong to.
type LorryPriorityCount struct {
	Family   string  `json:"family"`
	Category *string `json:"category"`
	Segments int     `json:"segments"`
	Routes   int     `json:"route_count"`
}

// LorryAlongItem is one restriction, once (its feature's first row along
// the road): its facts as published, its street (SEVAS's own column; none
// in ivm's), the first and last line points within reach (1-based, the
// line's order) and its point nearest the first of them.
type LorryAlongItem struct {
	ID           int64    `json:"id"`
	Family       string   `json:"family"`
	Kind         string   `json:"kind"`
	Sign         *string  `json:"sign"`
	Value        *float64 `json:"value"`
	Unit         *string  `json:"unit"`
	Exceptions   []string `json:"exceptions"`
	Times        *string  `json:"times"`
	Days         *string  `json:"days"`
	Street       *string  `json:"street"`
	Municipality *string  `json:"municipality"`
	K0           int      `json:"k0"`
	K1           int      `json:"k1"`
	Lat          *float64 `json:"lat"`
	Lon          *float64 `json:"lon"`
	LorryTexts   `json:"-"`
}

// LorryAlongSection is one priority section as the first and last line
// points it reaches.
type LorryAlongSection struct {
	Family   string  `json:"family"`
	Category *string `json:"category"`
	From     LatLon  `json:"from"`
	To       LatLon  `json:"to"`
}

// LorryAlongRow is what one network's statement reads along the motorway:
// the restrictions counted by kind, the priority sections counted per
// family and category, the families of its rows, the bounded lists and
// their uncut counts.
type LorryAlongRow struct {
	Kinds         []LorryKindCount
	Priority      []LorryPriorityCount
	Families      []string
	Items         []LorryAlongItem
	Sections      []LorryAlongSection
	ItemsTotal    int
	SectionsTotal int
}

// LorryNetworkRead is one network's read: its row, or the error that
// stopped it (a failed read costs its block, never the part).
type LorryNetworkRead struct {
	Row *LorryAlongRow
	Err error
}

// LorryRead is what the store reads for the lorry networks part: one read
// per network, in LorryNetworks' order, the motorway's register and its
// junctions (read when a row lists an entry).
type LorryRead struct {
	Networks []LorryNetworkRead
	Register Register
	Exits    []Junction
}

// LorryRestriction is one restriction placed on the motorway's junctions
// by its own point (ours): the junction pair or the one junction it lies
// at (nil when the register cannot place it).
type LorryRestriction struct {
	LorryAlongItem
	From, To *Junction
}

// LorryStretch is one network's priority sections joined where they meet
// on the register: the junctions it runs between (one when they are the
// same), its map point (its middle junction's) and how many sections it
// joins.
type LorryStretch struct {
	From, To *Junction
	At       LatLon
	Sections int
}

// LorryBlock is one network's block along the motorway: its publisher, the
// restrictions counted by kind (most first), the priority sections and
// routes, the families that answered, the ODbL databases among them, the
// restrictions and stretches placed in the road's order, how many the
// bounded lists leave out and how many the register could not place.
type LorryBlock struct {
	Network          LorryNetwork
	Kinds            []LorryKindCount
	Restrictions     int
	PrioritySegments int
	PriorityRoutes   int
	Credits          []string
	ODbLDatabases    []string
	Items            []LorryRestriction
	Stretches        []LorryStretch
	ItemsLeftOut     int
	SectionsLeftOut  int
	Unplaced         int
}

// Lorry is the lorry networks part: its outcome, a block per network with
// a row along the motorway, and the families it credits (the block's, and
// the location register when its junctions placed an entry).
type Lorry struct {
	Outcome string
	Blocks  []LorryBlock
	Credits []string
}

// LorryAlong judges the two networks' reads as the platform's motorway page
// does: a network that failed, holds no row of a family the key may read or
// counts neither a restriction nor a priority section is not listed (its
// region is elsewhere; a block never says none). Each block is counted
// apart, never added to another; its restrictions and stretches are placed
// on the register's junctions. Unavailable when every read failed.
func LorryAlong(r LorryRead, answering []string) Lorry {
	out := Lorry{Outcome: OutcomeEmpty, Blocks: []LorryBlock{}, Credits: []string{}}
	failed := 0
	placed := false
	for i, n := range LorryNetworks {
		if i >= len(r.Networks) {
			break
		}
		read := r.Networks[i]
		if read.Err != nil {
			failed++
			continue
		}
		if read.Row == nil {
			continue
		}
		b, ok := lorryBlock(r, n, *read.Row, answering)
		if !ok {
			continue
		}
		if len(b.Items)+len(b.Stretches) > 0 {
			placed = true
		}
		out.Blocks = append(out.Blocks, b)
		for _, f := range b.Credits {
			out.Credits = appendOnce(out.Credits, f)
		}
	}
	if failed > 0 && failed == len(r.Networks) {
		out.Outcome = OutcomeUnavailable
		return out
	}
	if len(out.Blocks) > 0 {
		out.Outcome = OutcomeOK
		if placed {
			out.Credits = appendOnce(out.Credits, TMCRegisterFamily)
		}
	}
	return out
}

// lorryBlock is one network's block, or false when it lists nothing.
func lorryBlock(r LorryRead, key string, row LorryAlongRow, answering []string) (LorryBlock, bool) {
	families := []string{}
	for _, f := range row.Families {
		if slices.Contains(answering, f) {
			families = append(families, f)
		}
	}
	if len(families) == 0 {
		return LorryBlock{}, false
	}
	b := LorryBlock{Network: LorryNetwork{Key: key, Publisher: lorryPublishers(families)}, Kinds: []LorryKindCount{}, Credits: families, ODbLDatabases: LorryODbLDatabases(families), Items: []LorryRestriction{}, Stretches: []LorryStretch{}}
	for _, k := range row.Kinds {
		if k.N > 0 {
			b.Kinds = append(b.Kinds, k)
			b.Restrictions += k.N
		}
	}
	for _, p := range row.Priority {
		b.PrioritySegments += p.Segments
		b.PriorityRoutes += p.Routes
	}
	if b.Restrictions == 0 && b.PrioritySegments == 0 {
		return LorryBlock{}, false
	}
	b.ItemsLeftOut = max(0, row.ItemsTotal-len(row.Items))
	b.SectionsLeftOut = max(0, row.SectionsTotal-len(row.Sections))
	type placedItem struct {
		LorryRestriction
		lo int
	}
	var items []placedItem
	for _, it := range row.Items {
		if !slices.Contains(answering, it.Family) {
			continue
		}
		var pts []ll
		if it.Lat != nil && it.Lon != nil && finite(*it.Lat) && finite(*it.Lon) {
			pts = []ll{{*it.Lat, *it.Lon}}
		}
		p := r.Register.placeOn(pts, nil)
		if !p.Placed() {
			b.Unplaced++
			continue
		}
		items = append(items, placedItem{LorryRestriction{LorryAlongItem: it, From: exitByCode(r.Exits, p.From), To: exitByCode(r.Exits, p.To)}, p.lo})
	}
	// The register's order; a stable sort keeps the read's order (the
	// first along the line) among the entries of one junction.
	slices.SortStableFunc(items, func(a, b placedItem) int { return a.lo - b.lo })
	for _, it := range items {
		b.Items = append(b.Items, it.LorryRestriction)
	}
	var sections []LorryAlongSection
	for _, s := range row.Sections {
		if slices.Contains(answering, s.Family) {
			sections = append(sections, s)
		}
	}
	stretches, unplaced := lorryStretches(r, sections)
	b.Stretches, b.Unplaced = stretches, b.Unplaced+unplaced
	return b, true
}

// lorryStretches are one network's priority sections as stretches between
// junctions: each section placed by the first and last line points it
// reaches, then joined while they overlap or meet at a junction (per
// network, so a SEVAS stretch never joins an ivm one). A section the
// register cannot place is counted, never shown as placed.
func lorryStretches(r LorryRead, sections []LorryAlongSection) ([]LorryStretch, int) {
	type span struct{ lo, hi, n int }
	var spans []span
	unplaced := 0
	for _, s := range sections {
		p := r.Register.placeOn([]ll{{s.From.Lat, s.From.Lon}, {s.To.Lat, s.To.Lon}}, nil)
		if !p.Placed() {
			unplaced++
			continue
		}
		spans = append(spans, span{p.lo, p.hi, 1})
	}
	slices.SortFunc(spans, func(a, b span) int {
		if a.lo != b.lo {
			return a.lo - b.lo
		}
		return a.hi - b.hi
	})
	var merged []span
	for _, x := range spans {
		if n := len(merged); n > 0 && x.lo <= merged[n-1].hi {
			merged[n-1].hi = max(merged[n-1].hi, x.hi)
			merged[n-1].n++
			continue
		}
		merged = append(merged, x)
	}
	out := make([]LorryStretch, len(merged))
	for i, m := range merged {
		a, z, mid := r.Register.Junctions[m.lo], r.Register.Junctions[m.hi], r.Register.Junctions[(m.lo+m.hi)/2]
		out[i] = LorryStretch{From: exitByCode(r.Exits, &a), To: exitByCode(r.Exits, &z), At: LatLon{mid.Lat, mid.Lon}, Sections: m.n}
	}
	return out, unplaced
}

// LorryNote is what the motorway page says under the lorry networks, once:
// the data is for information, the signs on site bind, it is not for route
// guidance; in language ("en", or German otherwise).
func LorryNote(language string) string {
	if language == "en" {
		return "For information only: only the signs on site are binding; the data is not meant for route guidance."
	}
	return "Nur zur Information: Verbindlich ist allein die Beschilderung vor Ort; die Daten sind nicht für die Routenführung bestimmt."
}

// LorryPriorityPlain is how the page words a priority stretch: a route the
// publisher recommends, neither an obligation nor a permission.
func LorryPriorityPlain(language string) string {
	if language == "en" {
		return "a route the publisher recommends for lorries – not an obligation and not a permission; the signs on site apply"
	}
	return "vom Herausgeber empfohlene Strecke für Lkw – keine Pflicht und keine Freigabe; es gilt die Beschilderung vor Ort"
}

// LorryODbLOffer is the share-alike offer the page states once for every
// ODbL database with a row on the card (the singular sentence for one, the
// plural for several, naming only those), its link word naming the page
// the offer's link (meta.attribution's shareAlikeOffer) leads to; "" for
// none. In language ("en", or German otherwise).
func LorryODbLOffer(dbs []string, language string) string {
	en := language == "en"
	switch {
	case len(dbs) == 0:
		return ""
	case len(dbs) == 1 && en:
		return "These lorry entries come from our database derived from “" + dbs[0] + "” (ODbL 1.0; its geometry comes from OpenStreetMap). We send a complete machine-readable copy (CSV) under the ODbL 1.0 free of charge on request – contact details in the imprint."
	case len(dbs) == 1:
		return "Diese Lkw-Einträge stammen aus unserer aus „" + dbs[0] + "“ abgeleiteten Datenbank (ODbL 1.0; die Geometrie stammt aus OpenStreetMap). Eine vollständige, maschinenlesbare Kopie (CSV) unter der ODbL 1.0 senden wir auf Anfrage kostenlos – Kontakt im Impressum."
	}
	open, closing, and := "„", "“", "und"
	if en {
		open, closing, and = "“", "”", "and"
	}
	quoted := make([]string, len(dbs))
	for i, d := range dbs {
		quoted[i] = open + d + closing
	}
	names := strings.Join(quoted[:len(quoted)-1], ", ") + " " + and + " " + quoted[len(quoted)-1]
	if en {
		// The approved English names the page "Impressum", as the German does.
		return "The entries from " + names + " on this card come from our databases derived from them (each ODbL 1.0; the geometry comes from OpenStreetMap). We send a complete machine-readable copy (CSV) of each of these databases under the ODbL 1.0 free of charge on request – contact details in the Impressum."
	}
	return "Die Einträge aus " + names + " auf dieser Karte stammen aus unseren davon abgeleiteten Datenbanken (je ODbL 1.0; die Geometrie stammt aus OpenStreetMap). Eine vollständige, maschinenlesbare Kopie (CSV) jeder dieser Datenbanken unter der ODbL 1.0 senden wir auf Anfrage kostenlos – Kontakt im Impressum."
}
