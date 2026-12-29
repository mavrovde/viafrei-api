package places

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"strings"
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
	f, err := os.Open("testdata/resolve_world.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var w world
	if err := json.NewDecoder(z).Decode(&w); err != nil {
		t.Fatal(err)
	}
	return w
}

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
	r.names, r.similar, r.LandName, r.Kreis, r.KreisFamily, r.Suggestions = rowNaming{}, false, nil, nil, "", nil
	bare := func(all []Option) []Option {
		var out []Option
		for _, o := range all {
			o.names = rowNaming{}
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

// asRecorded reports whether an answer is the platform's, or departs from it
// as the naming rule says: what the platform answered with stands apart as
// the suggestion, the answer being none; the town given for a thing it does
// not hold is given only where the text names the town, without the note of
// what was missing; and a bare name is judged abroad by no list.
func asRecorded(got, want Resolution) bool {
	g := recorded(got)
	if reflect.DeepEqual(g, recorded(want)) {
		return true
	}
	at := func(lat, lon float64) bool {
		return len(got.Suggestions) > 0 && got.Suggestions[0].Lat == lat && got.Suggestions[0].Lon == lon
	}
	switch {
	case g.Kind == ResolvedNone && want.Kind == ResolvedPoint:
		return g.Reason == "not_found" && at(want.Lat, want.Lon)
	case g.Kind == ResolvedNone && want.Kind == ResolvedCandidates:
		return g.Reason == "not_found" && at(want.Options[0].Lat, want.Options[0].Lon)
	case g.Kind == ResolvedNone:
		return want.Reason == "outside_germany" && g.Reason == "not_found"
	}
	return g.Kind == ResolvedPoint && want.Kind == ResolvedPoint && g.Lat == want.Lat && g.Lon == want.Lon && missingNote.MatchString(want.Label)
}

// missingNote is what the platform's label says of a thing a town lacks.
var missingNote = regexp.MustCompile(`gemessen ab der Ortsmitte|measured from the town centre`)

// One subtest a text, each a leaf within the 2 s bound (TST-012), where the
// whole world in one test took 16 s. Not t.Parallel: thousands of parallel
// leaves under -race took every CPU of the runner and starved other packages'
// leaves past the bound (#249); one after the other they hold one CPU.
func TestResolveTheWorldAsThePlatformDoes(t *testing.T) {
	w := loadWorld(t)
	answered := 0
	for i, e := range w.Expect {
		t.Run(fmt.Sprintf("%04d-%s", i, e.Lang), func(t *testing.T) {
			got, err := Resolve(context.Background(), &replay{got: w.Reads}, e.Q, e.Lang)
			if err != nil || !asRecorded(got, e.R) {
				t.Errorf("%s %q:\n got  %+v %v\n want %+v", e.Lang, e.Q, got, err, e.R)
			}
			if got.Kind != ResolvedNone {
				answered++
			}
		})
	}
	// No rule that answers next to nothing passes: 1546 texts name a place of
	// the world.
	if answered < 1500 {
		t.Errorf("%d of %d texts answered", answered, len(w.Expect))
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
