package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// stubFeatures is a feature service never asked: the cards are stubbed.
type stubFeatures struct{ Features }

func TestTheCardsValidatorIsTheirsTogether(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	ok := func(tag, cc, age string) *cardAnswer {
		h := http.Header{"Etag": {tag}, "Cache-Control": {cc}}
		if age != "" {
			h.Set("Age", age)
		}
		return &cardAnswer{status: http.StatusOK, header: h}
	}
	answers := make([]*cardAnswer, len(placeCards))
	answers[0] = ok(`W/"a"`, "private, max-age=60", "10")
	answers[1] = ok(`W/"b"`, "private, max-age=30", "")
	etag, cc := cardsValidator(answers)
	if !strings.HasPrefix(etag, `W/"`) || cc != "private, max-age=30" {
		t.Fatalf("%q %q", etag, cc)
	}
	answers[1] = ok(`W/"c"`, "private, max-age=30", "")
	if other, _ := cardsValidator(answers); other == etag {
		t.Fatal("a card's new ETag kept the answer's")
	}
	answers[1] = ok(`W/"b"`, "private, max-age=30", "45")
	if _, cc := cardsValidator(answers); cc != "private, max-age=0" {
		t.Fatalf("an aged card: %q", cc)
	}
	for _, bad := range []*cardAnswer{
		ok("", "private, max-age=30", ""),
		ok(`W/"b"`, "no-store", ""),
		ok(`W/"b"`, "private, max-age=x", ""),
		{status: http.StatusServiceUnavailable, header: http.Header{"Etag": {`W/"b"`}, "Cache-Control": {"max-age=1"}}},
	} {
		answers[1] = bad
		if etag, cc := cardsValidator(answers); etag != "" || cc != "no-store" {
			t.Errorf("%v: %q %q", bad, etag, cc)
		}
	}
	if b, _ := rawJSON(nil).MarshalJSON(); string(b) != "null" {
		t.Fatalf("empty body: %s", b)
	}
}

func TestThePlaceCardsAnswerNotModifiedOnTheirETag(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	_, api := humatest.New(t)
	s := &server{cfg: config.Defaults(), features: stubFeatures{}, now: time.Now, at: time.Now,
		cards: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("a card without the request's deadline")
			}
			w.Header().Set("ETag", `W/"`+r.URL.Path+`"`)
			w.Header().Set("Cache-Control", "private, max-age=60")
			_, _ = w.Write([]byte(`{"data":[]}`))
		})}
	registerPlaceCards(api, s, huma.Operation{OperationID: "listPlaceCards", Method: http.MethodGet, Path: "/v1/place-cards",
		Responses: map[string]*huma.Response{}, Middlewares: huma.Middlewares{withTestDeadline}})
	first := api.Get("/v1/place-cards?at=52.52,13.405&place=koeln")
	etag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || etag == "" || !strings.Contains(first.Body.String(), `"neighbours":{"status":200,"answer":{"data":[]}}`) {
		t.Fatalf("%d %v %s", first.Code, first.Header(), first.Body)
	}
	again := api.Get("/v1/place-cards?at=52.52,13.405&place=koeln", "If-None-Match: "+etag)
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("%d %s", again.Code, again.Body)
	}
}

// withTestDeadline gives the request a deadline, as withDeadline does.
func withTestDeadline(ctx huma.Context, next func(huma.Context)) {
	c, cancel := context.WithTimeout(ctx.Context(), time.Second)
	defer cancel()
	next(huma.WithContext(ctx, c))
}
