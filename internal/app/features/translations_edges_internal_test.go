package features

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// writerFake is the translation cache's writer: no row is ever there. The
// queue's workers call it at once, so it counts atomically.
type writerFake struct{ stored atomic.Int64 }

func (w *writerFake) Has(context.Context, string, string, string) (string, bool, error) {
	return "", false, nil
}

func (w *writerFake) Locked(_ context.Context, _, _, _ string, fill func(string, bool) (string, bool)) (bool, error) {
	if _, ok := fill("", false); ok {
		w.stored.Add(1)
	}
	return true, nil
}

func (w *writerFake) Touch(context.Context, string, string, []string) error { return nil }

// downTranslator is a translator that does not answer. The queue's workers
// call it at once, so it counts atomically.
type downTranslator struct{ calls atomic.Int64 }

func (d *downTranslator) Translate(context.Context, string, string) translation.Outcome {
	d.calls.Add(1)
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
		FailureCool: time.Hour, RetryCool: time.Minute, WaitPoll: time.Millisecond, TouchFlush: time.Hour, DrainTimeout: time.Minute, AskTime: time.Second}
	q := translate.New(context.Background(), w, tr, set, time.Now, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	s := translating(&cacheFake{}, q)
	fr := WithMessageLanguage(context.Background(), "fr")
	for round := range 2 {
		items := []roads.Situation{
			{Family: "traffic_kassel", Description: text("Die A1 ist gesperrt.")},
			{Family: "traffic_kassel", Description: text("Achtung, Tiere am Rastplatz.")},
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
	if n := q.Counts(); tr.calls.Load() != 2 || n.Failed != 2 || n.Held != 2 || w.stored.Load() != 0 {
		t.Fatalf("calls %d, %+v, stored %d", tr.calls.Load(), n, w.stored.Load())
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
		{Family: "traffic_kassel", Author: "traffic_kassel"},
		{Family: "traffic_kassel", Author: "traffic_kassel", Detail: text("")},
	}}
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), m, nil)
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
		words[i] = "A7"
	}
	items := []roads.Situation{{Family: "traffic_kassel", Description: text("Sperrung auf " + strings.Join(words, ",") + ".")}}
	s.translateSituations(WithMessageLanguage(context.Background(), "fr"), items, "")
	if r := items[0].Translation; r == nil || r.State != translation.None || len(f.jobs) != 0 {
		t.Fatalf("%+v jobs %d", r, len(f.jobs))
	}
}

// TestNoRawCodeReachesAnAnsweredText (#105 B3): a situation's headline and
// description and a message's title and detail along a motorway carry no
// raw exchange-format code, in German too: a code is its glossary term, or taken
// out; a text of a family whose words may not be changed that carries one is
// left out, a title then ViaFrei's own word for the kind and said to be, and one
// that carries none stays word for word.
func TestNoRawCodeReachesAnAnsweredText(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	plain, end := "A1: zwischen A und B, Info: https://example.org/roadworks", roads.JamEnd{Text: "zwischen A und B"}
	items := []roads.Situation{
		{Family: "traffic_kassel", Headline: "roadClosed", Description: text("roadClosed zwischen A und B. heavyTraffic")},
		{Family: "traffic_kassel", Headline: "Stau"},
		{Family: "left_untranslated", Kind: roads.KindClosure, Headline: "roadClosed", Description: text("roadClosed zwischen A und B."), Subtitle: text("laneClosures"), PlaceText: text("Nord, roadClosed"),
			Towards: text("slowTraffic"), JamEnd: &roads.JamEnd{Text: "zwischen heavyTraffic und B"}},
		{Family: "autobahn", Headline: "A1 | AS McDorf", Description: &plain, Subtitle: &plain, PlaceText: &plain, JamEnd: &end},
	}
	s.translateSituations(WithMessageLanguage(context.Background(), "en"), items, "")
	if items[0].Headline != "Vollsperrung" || *items[0].Description != "Vollsperrung zwischen A und B." || items[1].Headline != "Stau" || items[1].Description != nil {
		t.Errorf("%q %q %q", items[0].Headline, *items[0].Description, items[1].Headline)
	}
	if v := items[2]; v.Headline != "Straßensperrung" || v.HeadlineBy != roads.HeadlineByViaFrei || *v.HeadlineIn != (roads.HeadlineIn{Lang: "en", Text: "Road closure"}) ||
		v.Description != nil || v.Subtitle != nil || v.PlaceText != nil || v.Towards != nil || v.JamEnd != nil || v.Translation != nil {
		t.Errorf("a code in words that may not be changed: %+v", v)
	}
	if v := items[3]; v.Headline != "A1 | AS McDorf" || v.HeadlineBy != "" || v.Description != &plain || v.Subtitle != &plain || v.PlaceText != &plain || v.JamEnd != &end {
		t.Errorf("a family whose words stay as published: %+v", v)
	}
	m := &roads.Messages{Items: []roads.AlongMessage{
		{Family: "traffic_kassel", Author: "traffic_kassel", Title: "stationaryTraffic", Detail: text("stationaryTraffic, 3 km")},
		{Family: "traffic_kassel", Author: "polizei_hamburg_lms", Title: "accident"},
	}}
	s.translateAlong(WithMessageLanguage(context.Background(), "pl"), m, nil)
	if m.Items[0].Title != "Stau" || *m.Items[0].Detail != "Stau, 3 km" || m.Items[1].Title != "Unfall" {
		t.Errorf("%q %q %q", m.Items[0].Title, *m.Items[0].Detail, m.Items[1].Title)
	}
	if r := m.Items[0].Translation; r == nil || len(r.Terms) != 1 || r.Terms[0] == "" || strings.Contains(r.Terms[0], "Traffic") {
		t.Errorf("%+v", r)
	}
}
