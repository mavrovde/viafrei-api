package store

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// affectedOf is a ranked board of stations, each "<id>@<district key>" (an
// empty key: a station of no known district).
func affectedOf(specs ...string) []transit.Affected {
	out := make([]transit.Affected, 0, len(specs))
	for _, s := range specs {
		id, region, _ := strings.Cut(s, "@")
		st := transit.Station{ID: id}
		if region != "" {
			st.RegionCode = &region
		}
		out = append(out, transit.Affected{Station: st, Families: []string{"t1"}})
	}
	return out
}

func idsOf(v []transit.Affected) []string {
	out := make([]string, 0, len(v))
	for _, a := range v {
		out = append(out, a.Station.ID)
	}
	return out
}

// viafrei-web#100: the board keeps the first limit stations of the whole
// ranking and the first limit of each Land, in the ranking's order, so the
// national answer is its prefix and a Land's answer is its own top, not the
// Land's share of the national top (2 of 5 on the Niedersachsen page).
func TestTheAffectedBoardKeepsTheNationalTopAndEachLandsOwnTop(t *testing.T) {
	ranked := affectedOf("a@09162", "b@09564", "c@03241", "d@09184", "e@", "f@03403", "g@03159", "h@09162", "i@03101")
	kept := affectedTop(ranked, 2)
	// a, b: the national top 2; c, f: Niedersachsen's top 2; g, i: its 3rd and
	// 4th, past the limit; d, h: Bayern's 3rd and 4th; e: no district.
	if want := []string{"a", "b", "c", "f"}; !slices.Equal(idsOf(kept), want) {
		t.Fatalf("kept %v, want %v", idsOf(kept), want)
	}
	for _, tc := range []struct {
		state string
		limit int
		want  []string
	}{
		{"", 2, []string{"a", "b"}},
		{"03", 2, []string{"c", "f"}},
		{"09", 2, []string{"a", "b"}},
		{"03", 1, []string{"c"}},
		{"05", 2, []string{}},
	} {
		if got := idsOf(affectedCut(kept, tc.state, tc.limit)); !slices.Equal(got, tc.want) {
			t.Errorf("state %q limit %d: %v, want %v", tc.state, tc.limit, got, tc.want)
		}
	}
}

// A station whose district key is shorter than a Land's is in no Land: it
// counts toward the national top only.
func TestAStationOfNoLandIsKeptOnlyInTheNationalTop(t *testing.T) {
	short := "0"
	ranked := affectedOf("a@09162", "b@")
	ranked[1].Station.RegionCode = &short
	ranked = append(ranked, affectedOf("c@")...)
	if got := idsOf(affectedTop(ranked, 1)); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("kept %v, want [a]", got)
	}
	if got := affectedLand(ranked[1]); got != "" {
		t.Fatalf("land of a one-digit key: %q", got)
	}
}

// A kept board answers a Land's question from the same read: the first limit
// of the Land's stations, each with its own families.
func TestAKeptAffectedBoardAnswersALandsQuestion(t *testing.T) {
	s := keptReadsStore()
	reads := 0
	read := func(context.Context, time.Time, int) (transit.AffectedBoard, error) {
		reads++
		return transit.AffectedBoard{Stations: affectedOf("a@09162", "b@03241", "c@03403", "d@03159"), Realtime: []string{"t1"}}, nil
	}
	ctx := context.Background()
	s.keptAffected(ctx, []string{"t1"}, 5, "03", read)
	s.affectedKept.step(ctx, 10*time.Second)
	b, ok := s.keptAffected(ctx, []string{"t1"}, 2, "03", read)
	if !ok || !slices.Equal(idsOf(b.Stations), []string{"b", "c"}) || reads != 1 {
		t.Fatalf("Land 03, limit 2: %v %t (reads %d)", idsOf(b.Stations), ok, reads)
	}
	b.Stations[0].Families[0] = "written"
	if again, _ := s.keptAffected(ctx, []string{"t1"}, 2, "03", read); again.Stations[0].Families[0] != "t1" {
		t.Fatal("a caller wrote into the kept board")
	}
	if n, _ := s.keptAffected(ctx, []string{"t1"}, 5, "", read); !slices.Equal(idsOf(n.Stations), []string{"a", "b", "c", "d"}) || reads != 1 {
		t.Fatalf("the national question from the same read: %v (reads %d)", idsOf(n.Stations), reads)
	}
}
