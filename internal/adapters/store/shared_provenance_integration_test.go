//go:build integration

package store_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A request's shared provenance read (one read of every family) answers each
// family set with the rows its own read gives, in German and English: a
// page's cards credit exactly what each card's operation credits on its own.
func TestASharedProvenanceReadIsEachReadsOwn(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	st := seeded(t)
	ctx := bounded(t)
	reg, err := st.Register(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, r := range reg {
		all = append(all, r.Family)
	}
	if len(all) < 3 {
		t.Fatalf("seed holds %d families", len(all))
	}
	for _, lang := range []string{"de", "en"} {
		shared := provenance.WithShared(ctx)
		for _, fams := range [][]string{all, all[:1], {all[2], all[0]}, {"nope"}, nil} {
			own, err := st.Provenance(ctx, fams, lang)
			if err != nil {
				t.Fatal(err)
			}
			got, err := st.Provenance(shared, fams, lang)
			if err != nil || !reflect.DeepEqual(got, own) {
				t.Errorf("%s %v: shared %+v %v\nown %+v", lang, fams, got, err, own)
			}
		}
	}
	ended, cancel := context.WithCancel(provenance.WithShared(ctx))
	cancel()
	if _, err := st.Provenance(ended, all, "de"); err == nil {
		t.Fatal("an ended request read")
	}
}
