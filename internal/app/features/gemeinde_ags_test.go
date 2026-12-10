package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A Gemeinde is read by its key from the places families the key may
// read, its family credited; one no family holds is not found, a failed
// read fails the answer, and a key with no places family is refused.
func TestAGemeindeIsReadByItsKey(t *testing.T) {
	req.Covers(t, "SEC-030")
	f := &fake{reg: registerOf("places"), agsGemeinde: places.AgsGemeinde{AGS: "05315000", Name: "Köln", Family: "f1"}}
	s := service(f, nil)
	k := key("commercial", []access.Scope{"places"}, "f1", "f2")
	g, a, err := s.GemeindeByAGS(context.Background(), k, "05315000")
	if err != nil || g.Name != "Köln" || !slices.Equal(f.gotGemAGS, []string{"05315000"}) || len(f.gotAGSFams) == 0 ||
		!slices.Equal(names(a.Families), []string{"f1"}) || !a.At.Equal(now) {
		t.Fatalf("%+v %+v %v, asked %v %v", g, a, err, f.gotGemAGS, f.gotAGSFams)
	}
	f.agsErr = places.ErrNotFound
	if _, _, err := s.GemeindeByAGS(context.Background(), k, "99999999"); !errors.Is(err, places.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	boom := errors.New("boom")
	f.agsErr = boom
	if _, _, err := s.GemeindeByAGS(context.Background(), k, "05315000"); !errors.Is(err, boom) {
		t.Errorf("read: %v", err)
	}
	f.agsErr = nil
	if _, _, err := s.GemeindeByAGS(context.Background(), key("commercial", []access.Scope{"places"}, "nothing"), "05315000"); err == nil {
		t.Error("a key with no places family must be refused")
	}
}
