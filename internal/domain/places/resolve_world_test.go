package places

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// testdata/resolve_world.json.gz is a synthetic world asked close to two
// thousand place texts, in both languages: the reads the store answered on
// it (by read and arguments) and what the platform's resolvePlace answered
// on the same rows, each a generated record, none written by hand. The
// world's rows are the store's testdata/resolve_world.sql.gz, which the
// store's integration test resolves the same texts over.
type world struct {
	Reads  map[string]json.RawMessage `json:"reads"`
	Expect []struct {
		Q    string     `json:"q"`
		Lang string     `json:"lang"`
		R    Resolution `json:"r"`
	} `json:"expect"`
}

func loadWorld(t *testing.T) world {
	t.Helper()
	w, err := theWorld()
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// theWorld is read once for every test, which only read it. Its eight megabytes
// are unpacked before they are decoded: a decoder of a stream scans what it
// has again each time it asks for more.
var theWorld = sync.OnceValues(func() (w world, err error) {
	f, err := os.Open("testdata/resolve_world.json.gz")
	if err != nil {
		return w, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return w, err
	}
	b, err := io.ReadAll(z)
	if err != nil {
		return w, err
	}
	err = json.Unmarshal(b, &w)
	return w, err
})

// replay answers each read from the world's record; failAt makes the
// read of that number (from 1) fail, calls counts them, and sites are the
// call stacks they came from.
type replay struct {
	got    map[string]json.RawMessage
	failAt int
	calls  int
	failed string
	sites  []string
}

func (r *replay) get(key string, args []any, v any) error {
	r.calls++
	pc := make([]uintptr, 64)
	r.sites = append(r.sites, fmt.Sprint(pc[:runtime.Callers(2, pc)]))
	if r.calls == r.failAt {
		r.failed = key
		return errRead
	}
	a, _ := json.Marshal(args)
	if b, ok := r.got[key+"|"+string(a)]; ok {
		return json.Unmarshal(b, v)
	}
	return nil
}

func (r *replay) CandidateRows(_ context.Context, c CandidateRead) (v []GazetteerRow, err error) {
	return v, r.get("CandidateRows", []any{c}, &v)
}

func (r *replay) RoadRows(_ context.Context, road string, limit int) (v []GazetteerRow, err error) {
	return v, r.get("RoadRows", []any{road, limit}, &v)
}

func (r *replay) LandsNear(_ context.Context, lons, lats []float64, w float64, ids []string) (v map[int]string, err error) {
	return v, r.get("LandsNear", []any{lons, lats, w, ids}, &v)
}

func (r *replay) KreisNames(_ context.Context, keys []string) (v map[string]string, err error) {
	return v, r.get("KreisNames", []any{keys}, &v)
}

func (r *replay) ShownStops(_ context.Context, fold string, limit int) (v []GazetteerRow, err error) {
	return v, r.get("ShownStops", []any{fold, limit}, &v)
}

func (r *replay) JunctionsNamed(_ context.Context, core string, floor float64, limit int) (v []NamedJunction, err error) {
	return v, r.get("JunctionsNamed", []any{core, floor, limit}, &v)
}

// JunctionOfNames is a read the recorded platform never made: it knew a
// junction under the one form of its name alone.
func (r *replay) JunctionOfNames(context.Context, []string) (string, error) { return "", nil }

// StopOfNames is another: it knew a stop in the one order of its words.
func (r *replay) StopOfNames(context.Context, []string) (string, error) { return "", nil }

func (r *replay) LCLNear(_ context.Context, lons, lats []float64) (v [][]LCLPoint, err error) {
	if err = r.get("LCLNear", []any{lons, lats}, &v); err == nil && v == nil {
		v = make([][]LCLPoint, len(lons))
	}
	return v, err
}

func (r *replay) PoiRows(_ context.Context, p PoiRead) (v []PoiHit, err error) {
	return v, r.get("PoiRows", []any{p}, &v)
}

func (r *replay) PlaceWords(_ context.Context, words []string) ([]string, bool, error) {
	var v []json.RawMessage
	if err := r.get("PlaceWords", []any{words}, &v); err != nil {
		return nil, false, err
	}
	var held []string
	var loaded bool
	if len(v) == 2 {
		_ = json.Unmarshal(v[0], &held)
		_ = json.Unmarshal(v[1], &loaded)
	}
	return held, loaded, nil
}

func (r *replay) PostcodeOf(_ context.Context, code string) (v *Postcode, err error) {
	return v, r.get("PostcodeOf", []any{code}, &v)
}

func (r *replay) AddressRows(_ context.Context, stmt string, args []any) (v []AddressHit, err error) {
	return v, r.get("AddressRows", []any{stmt, args}, &v)
}

func (r *replay) StreetRows(_ context.Context, stmt string, args []any) (v []StreetHit, err error) {
	return v, r.get("StreetRows", []any{stmt, args}, &v)
}

func (r *replay) IsLoaded(_ context.Context, what string) (v bool, err error) {
	return v, r.get("Loaded", []any{what}, &v)
}

// recorded is a resolution as the platform's record holds one: without what
// this resolver says besides, and an empty list as none.
func recorded(r Resolution) Resolution {
	r.names, r.similar, r.LandName, r.Kreis, r.KreisFamily, r.Suggestions, r.PoiKey = rowNaming{}, false, nil, nil, "", nil, 0
	r.row = located{}
	bare := func(all []Option) []Option {
		var out []Option
		for _, o := range all {
			o.names, o.PoiKey = rowNaming{}, 0
			out = append(out, o)
		}
		return out
	}
	r.Alternatives, r.Options = bare(r.Alternatives), bare(r.Options)
	if len(r.SourceIDs) == 0 {
		r.SourceIDs = nil
	}
	return r
}

// asRecorded reports whether an answer is the platform's, or departs from it in
// a way the naming rule asks, and then of which class. The place an answer of
// none stands for is its first suggestion.
func asRecorded(q string, got, want Resolution) (class string, ok bool) {
	g := recorded(got)
	if reflect.DeepEqual(g, recorded(want)) {
		return "", true
	}
	near := func(lat, lon float64, o Option, km float64) bool { return distanceKm(lat, lon, o.Lat, o.Lon) <= km }
	// says reports whether a label says all the text does and, its brackets
	// aside, nothing else.
	says := func(label string) bool {
		all, bare, asked := words(normalizeName(label)), words(normalizeName(inBrackets.ReplaceAllString(label, ""))), words(normalizeName(q))
		return !slices.ContainsFunc(asked, func(w string) bool { return !slices.Contains(all, w) }) && !slices.ContainsFunc(bare, func(w string) bool { return !slices.Contains(asked, w) })
	}
	bearing := g.Options
	if g.Kind == ResolvedPoint {
		bearing = []Option{{Lat: g.Lat, Lon: g.Lon}}
	}
	switch {
	case g.Via == "poi":
		return "the thing of the very name asked for, in the town asked for", g.Kind == ResolvedPoint && says(g.Label) ||
			g.Kind == ResolvedCandidates && !slices.ContainsFunc(g.Options, func(o Option) bool { return !says(o.Label) })
	case want.Kind == ResolvedCandidates && g.Kind != ResolvedNone && len(bearing) < len(want.Options):
		return "those of a list that bear the name", !slices.ContainsFunc(bearing, func(o Option) bool {
			return !slices.ContainsFunc(want.Options, func(x Option) bool { return near(x.Lat, x.Lon, o, 0) })
		})
	case g.Kind == ResolvedNone && want.Kind == ResolvedNone:
		return "a country's name with no mark before it", want.Reason == "outside_germany" && g.Reason == "not_found"
	case g.Kind == ResolvedNone:
		was := Option{Lat: want.Lat, Lon: want.Lon}
		if want.Kind == ResolvedCandidates {
			was = want.Options[0]
		}
		return lostClass(q, want), g.Reason == "not_found" && len(got.Suggestions) > 0 && near(was.Lat, was.Lon, got.Suggestions[0], 0)
	case g.Kind == ResolvedPoint && want.Kind == ResolvedPoint && got.PlaceKind == "island":
		return "the island asked for, not the town of its name", missingNote.MatchString(want.Label)
	case g.Kind == ResolvedPoint && want.Kind == ResolvedPoint:
		return "the town the text names, without a missing thing", g.Lat == want.Lat && g.Lon == want.Lon && missingNote.MatchString(want.Label)
	}
	// The same towns by their official rows.
	return "the towns of a Land by their official rows", len(g.Options) == len(want.Options) && !slices.ContainsFunc(g.Options, func(o Option) bool {
		return o.AGS == "" || !slices.ContainsFunc(want.Options, func(x Option) bool { return near(x.Lat, x.Lon, o, 1) })
	})
}

var (
	asksAThing = regexp.MustCompile(`(?i)\b(?:krankenhaus|klinikum|hospital|marktplatz|market|dom|cathedral|hotels?|post\w*|rathaus|town hall|schloss|castle|burg|zoo|flughafen|airport|apotheke|pharmacy|tankstelle|parking|parkhaus|\w*museum|messe|trade fair|toiletten|st\. marien|uni\w*|schwimmbad|stadtbad|b.ckerei|kirche|pizzeria|\w+stra(?:ß|ss)e|hauptstr|lindenweg|unter den eichen|aral|dpd|paketshop|zob)`)
	asksARoad  = regexp.MustCompile(`(?i)\b(?:kreuz|dreieck|ausfahrt|a[skd]|junction|interchange|exit)\b|\(A\d+\)`)
	asksATrain = regexp.MustCompile(`(?i)\b(?:\w*bahnhof|hbf|bf|station)\b`)
	asksAPart  = regexp.MustCompile(`(?i)\b(?:mitte|altstadt|nordstadt|nord|s.d|ost|west)\b`)
)

// lostClass is why a text the platform gave a place for names none.
func lostClass(q string, want Resolution) string {
	switch {
	case missingNote.MatchString(want.Label):
		return "none: a thing the platform itself says the town lacks"
	case asksARoad.MatchString(q):
		return "none: a junction that is not held"
	case asksAThing.MatchString(q):
		return "none: a thing that is not held"
	case asksATrain.MatchString(q):
		return "none: a station that is not held"
	case asksAPart.MatchString(q):
		return "none: a part of a town that is not held"
	}
	return "none: " + q
}

// missingNote is what the platform's label says of a thing a town lacks.
var missingNote = regexp.MustCompile(`gemessen ab der Ortsmitte|measured from the town centre`)

// One subtest a text, each a leaf within the 2 s bound (TST-012), where the
// whole world in one test took 16 s. Not t.Parallel: thousands of parallel
// leaves under -race took every CPU of the runner and starved other packages'
// leaves past the bound (#249); one after the other they hold one CPU.
func TestResolveTheWorldAsThePlatformDoes(t *testing.T) {
	w := loadWorld(t)
	departed := map[string]int{}
	for i, e := range w.Expect {
		t.Run(fmt.Sprintf("%04d-%s", i, e.Lang), func(t *testing.T) {
			got, err := Resolve(context.Background(), &replay{got: w.Reads}, e.Q, e.Lang)
			class, ok := asRecorded(e.Q, got, e.R)
			if err != nil || !ok {
				t.Errorf("%s %q (%s):\n got  %+v %v\n want %+v", e.Lang, e.Q, class, got, err, e.R)
			}
			if class != "" {
				departed[class]++
			}
		})
	}
	// How many of the texts depart, by class: a rule that loses one more right
	// answer, or gives one more place that was not asked for, moves a number.
	want := map[string]int{
		"none: a thing the platform itself says the town lacks": 542,
		"none: a thing that is not held":                        220,
		"none: a junction that is not held":                     58,
		"none: a part of a town that is not held":               36,
		"none: a station that is not held":                      18,
		// The record holds no Neustadt in Hessen, and no read of a postcode; a
		// misspelt name is asked back.
		"none: Neustadt Hessen": 2, "none: Neustadt 31535": 2, "none: 31535 Neustadt": 2, "none: Neustatd": 2,
		"a country's name with no mark before it":                     6,
		"the thing of the very name asked for, in the town asked for": 124,
		"the island asked for, not the town of its name":              6,
		"the town the text names, without a missing thing":            10,
		"the towns of a Land by their official rows":                  2,
		"those of a list that bear the name":                          4,
	}
	if !maps.Equal(departed, want) {
		t.Errorf("departed from the record:\n got  %v\n want %v", departed, want)
	}
}

// Every read a resolution makes, failing, fails the resolution, but the
// LCL read: a junction's road then stays unknown, as the platform reads it.
// One subtest a text, one leaf a failing read, each within the 2 s bound
// (TST-012), one after the other for the reason above (#249).
//
// Under scripts/mutation.sh (MUTATION_RUN) each path of reads up to the
// failing one runs once, not once a text; a read is told by its call stack, for
// each place that reads returns the error by a line of its own: this test was four fifths of the
// package's time, and every mutant that lives pays it. Fewer leaves can only
// let a mutant live, never kill one, so the score is no kinder for it; every
// other run has them all.
func TestResolveTheWorldWithEachReadFailing(t *testing.T) {
	w := loadWorld(t)
	once, seen := os.Getenv("MUTATION_RUN") != "", map[string]bool{}
	for i, e := range w.Expect {
		t.Run(fmt.Sprintf("%04d-%s", i, e.Lang), func(t *testing.T) {
			count := &replay{got: w.Reads}
			if _, err := Resolve(context.Background(), count, e.Q, e.Lang); err != nil {
				t.Fatal(err)
			}
			// One leaf a failing read: a text makes up to 25 reads, and all
			// of them in one leaf passed the bound on a loaded runner.
			for k := 1; k <= count.calls; k++ {
				path := strings.Join(count.sites[:k], "")
				if once && seen[path] {
					continue
				}
				seen[path] = true
				t.Run(fmt.Sprintf("read%02d", k), func(t *testing.T) {
					r := &replay{got: w.Reads, failAt: k}
					if _, err := Resolve(context.Background(), r, e.Q, e.Lang); err == nil && r.failed != "LCLNear" {
						t.Errorf("%q: read %d (%s) failing: no error", e.Q, k, r.failed)
					}
				})
			}
		})
	}
}
