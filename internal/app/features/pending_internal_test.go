package features

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// rowsOf is a translation cache the fill writes and the answers read.
type rowsOf struct{ *cacheFake }

func (r rowsOf) Has(_ context.Context, key, _, _ string) (string, bool, error) {
	v, ok := r.rows[key]
	return v, ok, nil
}

func (r rowsOf) Locked(_ context.Context, key, _, _ string, fill func(string, bool) (string, bool)) (bool, error) {
	if v, ok := fill("", false); ok {
		r.rows[key] = v
	}
	return true, nil
}

func (rowsOf) Touch(context.Context, string, string, []string) error { return nil }

type slopes struct{}

func (slopes) Translate(_ context.Context, model, _ string) translation.Outcome {
	return translation.Outcome{Text: "slope slipped", Model: translation.ModelVersion(model)}
}

// TestAnAnswerSaysWhatItShowsPending: every text an answer shows pending is
// told with what its translation waits for, and that is there as soon as the
// fill stored it; the next answer shows it and waits for nothing.
func TestAnAnswerSaysWhatItShowsPending(t *testing.T) {
	c := &cacheFake{rows: map[string]string{}}
	q := translate.New(context.Background(), rowsOf{c}, slopes{}, translate.Settings{MaxPending: 9, CoolingMax: 9, TouchedMax: 9, WaitAsks: 1, AskTime: time.Second, TouchFlush: time.Hour}, time.Now, slog.New(slog.DiscardHandler))
	// no worker runs yet: the sentence waits
	s := translating(c, q)
	ask := func() (*translation.Result, []PendingText) {
		var told []PendingText
		var r *translation.Result
		ctx := WithPending(english(), func(p PendingText) { told = append(told, p) })
		s.translateTexts(ctx, nil, []freeText{origin{family: "nms_events"}.beside(text("Hang abgerutscht"), &r)})
		return r, told
	}
	r, told := ask()
	if r.State != translation.Pending || len(told) != 1 || told[0].Tag == "" || told[0].Landed() {
		t.Fatalf("%+v %+v", r, told)
	}
	key := translation.Key("Hang abgerutscht")
	c.rows[key] = "slope slipped"
	if r, now := ask(); r.State != translation.Done || len(now) != 0 {
		t.Errorf("the next answer: %+v %+v", r, now)
	}
	working := translate.New(context.Background(), rowsOf{&cacheFake{rows: map[string]string{}}}, slopes{}, translate.Settings{Workers: 1, MaxPending: 9, CoolingMax: 9, TouchedMax: 9, WaitAsks: 1, AskTime: time.Second, TouchFlush: time.Hour}, time.Now, slog.New(slog.DiscardHandler))
	s = translating(&cacheFake{}, working)
	_, told = ask()
	working.Drain(context.Background())
	if len(told) != 1 || !told[0].Landed() {
		t.Errorf("stored, and not told: %+v", told)
	}
}
