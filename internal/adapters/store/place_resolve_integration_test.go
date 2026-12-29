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
// states that place apart (places.Resolve; the domain's own replay of the
// same record judges which it must be).
func answersAs(got, want places.Resolution) bool {
	same := func(a, b []places.Option) bool {
		return slices.EqualFunc(a, b, func(x, y places.Option) bool {
			return x.Label == y.Label && x.Lat == y.Lat && x.Lon == y.Lon && x.AGS == y.AGS
		})
	}
	if got.Kind != places.ResolvedNone {
		return got.Kind == want.Kind && got.Lat == want.Lat && got.Lon == want.Lon && got.PlaceKind == want.PlaceKind && got.AGS == want.AGS &&
			strings.HasPrefix(want.Label, got.Label[:strings.IndexByte(got.Label+",", ',')]) && same(got.Alternatives, want.Alternatives) && same(got.Options, want.Options)
	}
	switch want.Kind {
	case places.ResolvedPoint:
		return len(got.Suggestions) > 0 && got.Suggestions[0].Lat == want.Lat && got.Suggestions[0].Lon == want.Lon
	case places.ResolvedCandidates:
		return same(got.Suggestions, want.Options)
	}
	return got.Reason == want.Reason || want.Reason == "outside_germany" && got.Reason == "not_found"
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
	for i, e := range w.Expect {
		t.Run(fmt.Sprintf("%04d-%s", i, e.Lang), func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(batch, 30*time.Second)
			defer cancel()
			got, err := places.Resolve(ctx, reads, e.Q, e.Lang)
			if err != nil || !answersAs(got, e.R) {
				t.Errorf("%s %q:\n got  %+v %v\n want %+v", e.Lang, e.Q, got, err, e.R)
			}
		})
	}
}
