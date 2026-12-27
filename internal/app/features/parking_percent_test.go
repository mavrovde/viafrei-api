package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// percentOf is a report as the lorry-park source whose terms need accepting
// sends it: a percentage and a status, no free and no total count.
func percentOf(pct float64, fam string) *parking.Occupancy {
	return &parking.Occupancy{Percent: &pct, State: parking.StateFilling, Family: fam}
}

// TestTheOccupancyPercentageIsGatedWithItsReport (api#111 A1, K5 B1 to B3,
// B9): the percentage is part of the report, so it is given exactly when
// the report is. One of ViaFrei's own keys gets it once its request accepts
// the family's terms, with no free and no total count made up beside it.
// Without the acceptance the site is listed without the report. A public
// key's read never takes the gated family's reports, whatever its request
// accepts, and neither does any key's with the one switch
// (sources.terms_gated_off) set: no percentage can be read, and a report of
// that family handed back all the same is refused, not answered.
func TestTheOccupancyPercentageIsGatedWithItsReport(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030", "SEC-034")
	accepted := access.WithAccepted(context.Background(), []string{"p2-terms-1"})
	read := func(ctx context.Context, k access.Record, gatedOff bool) (features.Answer[parking.Site], *fake, error) {
		// A national site of an open family whose newest report is the
		// gated family's, beside a site of the open family alone.
		f := &fake{parks: []parking.Site{{ID: "a", Family: "p1", Occupancy: free(3, "p1")}, {ID: "b", Family: "p1", Occupancy: percentOf(85, "p2")}}}
		svc := features.New(features.Repositories{Register: f, Charging: f, Parking: f, Places: f},
			features.Settings{Language: "en", PartDeadline: 50 * time.Millisecond, TermsGatedOff: gatedOff}, func() time.Time { return now })
		a, err := svc.Parking(ctx, k, parking.Query{})
		return a, f, err
	}
	ask := func(ctx context.Context, k access.Record) (features.Answer[parking.Site], *fake) {
		t.Helper()
		a, f, err := read(ctx, k, false)
		if err != nil {
			t.Fatal(err)
		}
		return a, f
	}
	own, public := ownKey("commercial", allScopes, everything...), key("commercial", allScopes, everything...)

	a, f := ask(accepted, own)
	if !slices.Contains(f.gotOccupancy, "p2") || len(a.Items) != 2 {
		t.Fatalf("accepted: reports of %v, items %+v", f.gotOccupancy, a.Items)
	}
	if o := a.Items[1].Occupancy; o == nil || o.Percent == nil || *o.Percent != 85 || o.Free != nil || o.Total != nil || a.Items[1].TermsRequired {
		t.Errorf("accepted: the report %+v of %+v", o, a.Items[1])
	}

	a, _ = ask(context.Background(), own)
	if len(a.Items) != 2 || a.Items[1].Occupancy != nil || !a.Items[1].TermsRequired {
		t.Errorf("without the acceptance the report is not withheld: %+v", a.Items)
	}

	for _, c := range []struct {
		name     string
		ctx      context.Context
		key      access.Record
		gatedOff bool
	}{
		{"a public key gets no percentage", accepted, public, false},
		{"a public key, no acceptance", context.Background(), public, false},
		{"terms_gated_off gives none, an own key", accepted, own, true},
		{"terms_gated_off gives none, a public key", accepted, public, true},
	} {
		a, f, err := read(c.ctx, c.key, c.gatedOff)
		if slices.Contains(f.gotOccupancy, "p2") || slices.Contains(f.gotListed, "p2") {
			t.Errorf("%s: the read takes the gated family: listed %v, reports of %v", c.name, f.gotListed, f.gotOccupancy)
		}
		if err == nil || len(a.Items) != 0 {
			t.Errorf("%s: a report of the gated family is answered: %+v, %v", c.name, a.Items, err)
		}
	}
}

// TestAGatedFigureIsGivenOnlyBesideItsNotes (api#111 K5, B5, the steward's
// ruling of 2026-12-22): a figure of the family whose terms need accepting
// is given only beside its condition, in the answer's language, and its German
// purpose note. With both in the
// register the answer carries the report and both notes, whatever language
// is asked; with either missing the report is taken off (no state, no
// percentage), the family is not credited, and the answer names it as a
// family whose notes are missing (Unnoted), which is neither "no data" nor
// a family switched off (Unavailable). The site and the open family's
// report beside it stay.
func TestAGatedFigureIsGivenOnlyBesideItsNotes(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030", "ENV-003")
	condIn := func(lang string) provenance.Note {
		return provenance.Note{Kind: provenance.Condition, Text: "p2 condition", Lang: lang}
	}
	cond := condIn("en")
	purpose := provenance.Note{Kind: provenance.Purpose, Text: "p2 Zweck", Lang: "de"}
	ask := func(lang string, notes ...provenance.Note) features.Answer[parking.Site] {
		t.Helper()
		f := &fake{parks: []parking.Site{{ID: "a", Family: "p1", Occupancy: free(3, "p1")}, {ID: "b", Family: "p1", Occupancy: percentOf(85, "p2")}},
			notes: map[string][]provenance.Note{"p2": notes}}
		ctx := features.WithLanguage(access.WithAccepted(context.Background(), []string{"p2-terms-1"}), lang)
		a, err := service(f, nil).Parking(ctx, ownKey("commercial", allScopes, everything...), parking.Query{})
		if err != nil {
			t.Fatal(err)
		}
		if len(a.Items) != 2 || a.Items[0].Occupancy == nil {
			t.Fatalf("the sites and the open report: %+v", a.Items)
		}
		return a
	}
	for _, lang := range []string{"de", "en"} {
		a := ask(lang, condIn(lang), purpose)
		if o := a.Items[1].Occupancy; o == nil || o.Percent == nil || *o.Percent != 85 || len(a.Unavailable)+len(a.Unnoted) != 0 || a.Partial {
			t.Errorf("%s, both notes: report %+v, unavailable %v, unnoted %v, partial %v", lang, o, a.Unavailable, a.Unnoted, a.Partial)
		}
		if got := provenance.Notes(a.Families, provenance.Purpose); !slices.Equal(got, []string{"p2 Zweck"}) {
			t.Errorf("%s: the purpose note %q", lang, got)
		}
		if got := provenance.Notes(a.Families, provenance.Condition); !slices.Equal(got, []string{"p2 condition"}) {
			t.Errorf("%s: the condition note %q", lang, got)
		}
	}
	for name, notes := range map[string][]provenance.Note{"no purpose note": {cond}, "no German purpose note": {cond, {Kind: provenance.Purpose, Text: "p2 purpose", Lang: "en"}}, "no condition note": {purpose}, "a condition in German alone": {condIn("de"), purpose}, "no note": nil} {
		a := ask("en", notes...)
		if a.Items[1].Occupancy != nil || a.Items[1].TermsRequired {
			t.Errorf("%s: the report is given: %+v", name, a.Items[1])
		}
		if !slices.Equal(a.Unnoted, []string{"p2"}) || len(a.Unavailable) != 0 || a.Partial || !a.Unanswered || !slices.Equal(names(a.Families), []string{"p1"}) || a.Terms != nil {
			t.Errorf("%s: unnoted %v, unavailable %v, partial %v, credited %v, terms %+v", name, a.Unnoted, a.Unavailable, a.Partial, names(a.Families), a.Terms)
		}
	}
	// The register cannot be read: no answer, never the figure without its
	// notes.
	f := &fake{parks: []parking.Site{{ID: "a", Family: "p1"}, {ID: "b", Family: "p1", Occupancy: percentOf(85, "p2")}}, provErr: errors.New("register down"), provErrOnCall: 1}
	accepted := access.WithAccepted(context.Background(), []string{"p2-terms-1"})
	if a, err := service(f, nil).Parking(accepted, ownKey("commercial", allScopes, everything...), parking.Query{}); err == nil || len(a.Items) != 0 {
		t.Errorf("an unread register: %+v, %v", a.Items, err)
	}
}

// TestAStaticCapacityIsCreditedByItsSitesOwnFamily (api#111 A1 as amended,
// the steward's ruling of 2026-12-22): a site's static capacity is the
// site's own figure, so the answer credits it by the site's own family
// beside the family of the report. This is the lorry parks' case: a site
// of the national static table (the open family) whose report is the gated
// family's carries both credit lines, and keeps its capacity and its own
// line when the gated report is withheld (the terms not accepted, or its
// register notes missing); a site the gated family alone lists (its own static data) is
// listed only once the terms are accepted, then with its capacity and that
// family's line.
func TestAStaticCapacityIsCreditedByItsSitesOwnFamily(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "ENV-003")
	forty, twelve := 40, 12
	parks := []parking.Site{
		{ID: "a", Family: "p1", CapacityTruck: &forty, Occupancy: percentOf(85, "p2")},
		{ID: "b", Family: "p2", CapacityTruck: &twelve},
	}
	ask := func(ctx context.Context) features.Answer[parking.Site] {
		t.Helper()
		a, err := service(&fake{parks: slices.Clone(parks)}, nil).Parking(ctx, ownKey("commercial", allScopes, everything...), parking.Query{})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := ask(context.Background())
	if len(a.Items) != 1 || a.Items[0].ID != "a" || a.Items[0].CapacityTruck == nil || *a.Items[0].CapacityTruck != 40 || a.Items[0].Occupancy != nil {
		t.Errorf("before the acceptance: %+v", a.Items)
	}
	if !slices.Equal(names(a.Families), []string{"p1"}) {
		t.Errorf("before the acceptance the capacity is credited by %v, want its site's family alone", names(a.Families))
	}
	a = ask(access.WithAccepted(context.Background(), []string{"p2-terms-1"}))
	if len(a.Items) != 2 || a.Items[0].Occupancy == nil || a.Items[0].CapacityTruck == nil || a.Items[1].CapacityTruck == nil || *a.Items[1].CapacityTruck != 12 {
		t.Fatalf("after the acceptance: %+v", a.Items)
	}
	if !slices.Equal(names(a.Families), []string{"p1", "p2"}) {
		t.Errorf("after the acceptance: credited %v, want the capacity's family and the report's", names(a.Families))
	}
	// The gated family's notes are missing: its report is taken off, and
	// the open family's site keeps its capacity and its own line.
	f := &fake{parks: []parking.Site{{ID: "a", Family: "p1", CapacityTruck: &forty, Occupancy: percentOf(85, "p2")}, {ID: "c", Family: "p1"}},
		notes: map[string][]provenance.Note{}}
	a, err := service(f, nil).Parking(access.WithAccepted(context.Background(), []string{"p2-terms-1"}), ownKey("commercial", allScopes, everything...), parking.Query{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Items) != 2 || a.Items[0].Occupancy != nil || a.Items[0].CapacityTruck == nil || *a.Items[0].CapacityTruck != 40 {
		t.Errorf("notes missing: %+v", a.Items)
	}
	if !slices.Equal(names(a.Families), []string{"p1"}) || !slices.Equal(a.Unnoted, []string{"p2"}) {
		t.Errorf("notes missing: credited %v, unnoted %v", names(a.Families), a.Unnoted)
	}
}
