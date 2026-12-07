package provenance_test

import (
	"context"
	"errors"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func fam(name string) provenance.Family {
	return provenance.Family{Source: access.Source{Family: name}, Notes: []provenance.Note{{Text: name}}}
}

// One read of every family answers each ask with its own families, in the
// read's order; a failed read is not kept.
func TestASharedReadAnswersEachAskWithItsFamilies(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	if provenance.SharedOf(context.Background()) != nil {
		t.Fatal("an unmarked request shares")
	}
	ctx := provenance.WithShared(context.Background())
	sh := provenance.SharedOf(ctx)
	reads, fail := 0, true
	all := func(_ context.Context, lang string) ([]provenance.Family, error) {
		reads++
		if fail {
			return nil, errors.New("down")
		}
		return []provenance.Family{fam("a-" + lang), fam("b-" + lang), fam("c-" + lang)}, nil
	}
	if _, err := sh.Pick(ctx, []string{"a-de"}, "de", all); err == nil {
		t.Fatal("a failed read answered")
	}
	fail = false
	got, err := sh.Pick(ctx, []string{"c-de", "a-de", "x"}, "de", all)
	if err != nil || len(got) != 2 || got[0].Source.Family != "a-de" || got[1].Source.Family != "c-de" {
		t.Fatalf("%v %v", got, err)
	}
	got[0].Notes[0].Text = "changed"
	again, _ := sh.Pick(ctx, []string{"a-de"}, "de", all)
	if reads != 2 || again[0].Notes[0].Text != "a-de" {
		t.Fatalf("reads %d, notes %v", reads, again[0].Notes)
	}
	if none, _ := sh.Pick(ctx, []string{"x"}, "de", all); none == nil || len(none) != 0 {
		t.Fatalf("no family: %#v", none)
	}
	if en, _ := sh.Pick(ctx, []string{"b-en"}, "en", all); reads != 3 || len(en) != 1 {
		t.Fatalf("another language: %d %v", reads, en)
	}
}

func TestAnAskWhoseRequestEndsWhileWaitingStops(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	ctx := provenance.WithShared(context.Background())
	sh := provenance.SharedOf(ctx)
	in, out := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = sh.Pick(ctx, nil, "de", func(context.Context, string) ([]provenance.Family, error) {
			close(in)
			<-out
			return nil, nil
		})
	}()
	<-in
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := sh.Pick(ended, nil, "de", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
	close(out)
}
