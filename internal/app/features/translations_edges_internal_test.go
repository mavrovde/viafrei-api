package features

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// writerFake is the translation cache's writer: no row is ever there.
type writerFake struct{ stored int }

func (w *writerFake) Has(context.Context, string, string, string) (string, bool, error) {
	return "", false, nil
}

func (w *writerFake) Locked(_ context.Context, _, _, _ string, fill func(string, bool) (string, bool)) (bool, error) {
	if _, ok := fill("", false); ok {
		w.stored++
	}
	return true, nil
}

func (w *writerFake) Touch(context.Context, string, string, []string) error { return nil }

// downTranslator is a translator that does not answer.
type downTranslator struct{ calls int }

func (d *downTranslator) Translate(context.Context, string, string) translation.Outcome {
	d.calls++
	return translation.Outcome{Reason: translation.Unavailable}
}

// TestATranslatorThatIsDownLeavesEveryMessagePending (#105 D3): with the
// fill running and its translator down, every message is answered pending
// with its German original unchanged, again and again, and nothing fails
// the answer; the fill counts the failure and asks again only after its
// retry pause.
func TestATranslatorThatIsDownLeavesEveryMessagePending(t *testing.T) {
	tr := &downTranslator{}
	w := &writerFake{}
	set := translate.Settings{MaxPending: 10, CoolingMax: 10, TouchedMax: 10, WaitAsks: 1, Workers: 2,
		FailureCool: time.Hour, RetryCool: time.Minute, WaitPoll: time.Millisecond, TouchFlush: time.Hour, DrainTimeout: time.Minute}
	q := translate.New(context.Background(), w, tr, set, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	s := translating(&cacheFake{}, q)
	fr := WithMessageLanguage(context.Background(), "fr")
	for round := range 2 {
		items := []roads.Situation{
			{Family: "nms_events", Description: text("Die A1 ist gesperrt.")},
			{Family: "nms_events", Description: text("Achtung, Tiere am Rastplatz.")},
		}
		s.translateSituations(fr, items, "")
		q.Drain(context.Background())
		for i, v := range items {
			if v.Translation == nil || v.Translation.State != translation.Pending || v.Translation.Text != "" {
				t.Fatalf("round %d, %d: %+v", round, i, v.Translation)
			}
		}
		if *items[0].Description != "Die A1 ist gesperrt." || *items[1].Description != "Achtung, Tiere am Rastplatz." {
			t.Fatalf("round %d: the German changed: %v %v", round, *items[0].Description, *items[1].Description)
		}
	}
	if n := q.Counts(); tr.calls != 2 || n.Failed != 2 || n.Held != 2 || w.stored != 0 {
		t.Fatalf("calls %d, %+v, stored %d", tr.calls, n, w.stored)
	}
}

// TestNullAndEmptyTextsDiffer (#105 D2): a message with no text (null) and
// one with an empty text are both left untranslated and hand nothing to
// the fill; each keeps its own value, null or empty.
func TestNullAndEmptyTextsDiffer(t *testing.T) {
	f := &fillFake{}
	c := &cacheFake{}
	s := translating(c, f)
	m := &roads.Messages{Items: []roads.AlongMessage{
		{Family: "nms_events", Author: "nms_events"},
		{Family: "nms_events", Author: "nms_events", Detail: text("")},
	}}
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), m)
	if m.Items[0].Translation != nil || m.Items[1].Translation != nil || len(f.jobs) != 0 || c.reads != 0 {
		t.Fatalf("%+v %+v jobs %v reads %d", m.Items[0].Translation, m.Items[1].Translation, f.jobs, c.reads)
	}
	if m.Items[0].Detail != nil || m.Items[1].Detail == nil || *m.Items[1].Detail != "" {
		t.Fatalf("null %v, empty %v", m.Items[0].Detail, m.Items[1].Detail)
	}
}

// TestASentenceOverThePlaceholderLimitIsAnsweredGerman (#105 D1): a
// message holding a sentence no translation could carry is none, German
// for good, and the sentence is never handed to the fill.
func TestASentenceOverThePlaceholderLimitIsAnsweredGerman(t *testing.T) {
	f := &fillFake{}
	s := translating(&cacheFake{}, f)
	words := make([]string, translation.MaxSlots+1)
	for i := range words {
		words[i] = "12:" + []string{"00", "15", "30", "45"}[i%4]
	}
	items := []roads.Situation{{Family: "nms_events", Description: text("Sperrung um " + strings.Join(words, " und ") + " Uhr.")}}
	s.translateSituations(WithMessageLanguage(context.Background(), "fr"), items, "")
	if r := items[0].Translation; r == nil || r.State != translation.None || len(f.jobs) != 0 {
		t.Fatalf("%+v jobs %d", r, len(f.jobs))
	}
}
