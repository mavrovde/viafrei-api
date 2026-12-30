//go:build integration

package store_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

func gunzip(t *testing.T, path string) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// answersAs reports whether an answer over the statements is the platform's
// (its label, its place, its options), or, where the text is no name of it,
// states that place apart (places.Resolve); departs is set where it is another
// answer. The domain's own replay of the same record judges which text may
// depart, and how (TestResolveTheWorldAsThePlatformDoes).
func answersAs(got, want places.Resolution) (departs, ok bool) {
	same := func(a, b []places.Option) bool {
		return slices.EqualFunc(a, b, func(x, y places.Option) bool {
			return x.Label == y.Label && x.Lat == y.Lat && x.Lon == y.Lon && x.AGS == y.AGS
		})
	}
	switch {
	case got.Kind == places.ResolvedNone && want.Kind == places.ResolvedPoint:
		return true, len(got.Suggestions) > 0 && got.Suggestions[0].Lat == want.Lat && got.Suggestions[0].Lon == want.Lon
	case got.Kind == places.ResolvedNone && want.Kind == places.ResolvedCandidates:
		return true, same(got.Suggestions, want.Options)
	case got.Kind == places.ResolvedNone:
		return got.Reason != want.Reason, got.Reason == want.Reason || want.Reason == "outside_germany" && got.Reason == "not_found"
	}
	if got.Kind == want.Kind && got.Lat == want.Lat && got.Lon == want.Lon && got.PlaceKind == want.PlaceKind && got.AGS == want.AGS &&
		strings.HasPrefix(want.Label, got.Label[:strings.IndexByte(got.Label+",", ',')]) && same(got.Alternatives, want.Alternatives) && same(got.Options, want.Options) {
		return false, true
	}
	return true, true
}

// The resolver over the store's statements answers the synthetic world
// (testdata/resolve_world.sql.gz, the rows the domain's replay fixture was
// recorded on) as the platform did, text for text, in both languages.
func TestResolveTheWorldOverTheStatements(t *testing.T) {
	st, _ := private(t, string(gunzip(t, "testdata/resolve_world.sql.gz")))
	var w struct {
		Expect []struct {
			Q    string            `json:"q"`
			Lang string            `json:"lang"`
			R    places.Resolution `json:"r"`
		} `json:"expect"`
	}
	if err := json.Unmarshal(gunzip(t, "../../domain/places/testdata/resolve_world.json.gz"), &w); err != nil {
		t.Fatal(err)
	}
	reads := st.ResolveReads([]string{"geonames", "db_stada", "delfi_zhv", "bkg_gvisys", "osm", "bast_lcl", "autobahn"})
	// Every read under the test's batch, so the parity replay reads the
	// world too, its checks side by side after the questions.
	batch := store.WithBatch(context.Background(), t)
	// One subtest a text, side by side, each a leaf within the 2 s bound
	// (TST-012); the parity set asks every question in its world shard.
	var none, other atomic.Int64
	t.Cleanup(func() {
		// As many as in the domain's replay, but for the four texts with a
		// postcode, which its record holds no read of and these tables answer.
		if n, o := none.Load(), other.Load(); n != 878 || o != 142 {
			t.Errorf("%d texts of a place name none, %d have another answer", n, o)
		}
	})
	for i, e := range w.Expect {
		t.Run(fmt.Sprintf("%04d-%s", i, e.Lang), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(batch, 30*time.Second)
			defer cancel()
			got, err := places.Resolve(ctx, reads, e.Q, e.Lang)
			departs, ok := answersAs(got, e.R)
			if departs && got.Kind == places.ResolvedNone && e.R.Kind != places.ResolvedNone {
				none.Add(1)
			} else if departs {
				other.Add(1)
			}
			if err != nil || !ok {
				t.Errorf("%s %q:\n got  %+v %v\n want %+v", e.Lang, e.Q, got, err, e.R)
			}
		})
	}
	// What no place bears the name of is looked for by its kind, in the town
	// and around it, and a misspelt name by what resembles it.
	for q, want := range map[string]string{
		"Apotheke, Lindau": "Apotheke am Markt, Lindau", "Neue Apotheke, Lindau": "Apotheke am Markt, Lindau", "Pizzeria Romma, Lindau": "Pizzeria Roma, Lindau",
	} {
		t.Run("kind/"+q, func(t *testing.T) {
			t.Parallel()
			got, err := places.Resolve(batch, reads, q, "de")
			var first string
			if len(got.Suggestions) > 0 {
				first = got.Suggestions[0].Label
			}
			if err != nil || got.Label != want && first != want {
				t.Errorf("%+v %v, want %s", got, err, want)
			}
		})
	}
}
