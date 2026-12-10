package features

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

type cacheAsked struct {
	lang, model string
	keys        []string
}

type cacheFake struct {
	rows  map[string]string
	err   error
	reads int
	got   cacheAsked
}

func (c *cacheFake) Translations(_ context.Context, lang, model string, keys []string) (map[string]string, error) {
	c.reads++
	c.got = cacheAsked{lang, model, keys}
	if c.err != nil {
		return nil, c.err
	}
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := c.rows[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}

type fillFake struct {
	jobs    []translation.Job
	touched []string
}

func (f *fillFake) Enqueue(j translation.Job) translate.Result {
	f.jobs = append(f.jobs, j)
	return translate.Queued
}

func (f *fillFake) Touch(_, _ string, keys []string) { f.touched = append(f.touched, keys...) }

func translating(c *cacheFake, f TranslationFill) *Service {
	repos := Repositories{TranslationFill: f}
	if c != nil {
		repos.Translations = c
	}
	return New(repos, Settings{UntranslatedFamilies: []string{"traffic_berlin"}}, time.Now)
}

func text(s string) *string { return &s }

// A message is translated only in a language other than German asked, from
// a family the platform's licence list permits and the settings do not
// leave untranslated: done from the cache, its names filled back into the
// masked translation, pending with its missing masked sentences handed to
// the fill, the rows read touched, in one read; the road operator's items
// carry no note and are never translated, nor a text the entry rule
// empties.
func TestTheMessagesAreTranslatedFromTheCacheInOneRead(t *testing.T) {
	hit := translation.Key("Die [1] ist gesperrt.")
	c := &cacheFake{rows: map[string]string{hit: "La [1] est fermée."}}
	f := &fillFake{}
	s := translating(c, f)
	items := []roads.Situation{
		{Family: "nms_events", Description: text("Die A1 ist gesperrt.")},
		{Family: "nms_events", Description: text("Die A1 ist gesperrt. Stau auf 5 km.")},
		{Family: "traffic_bw", Description: text("Die A1 ist gesperrt.")},
		{Family: "nms_events"},
		{Family: roads.MotorwayFamily, Description: text("Die A1 ist gesperrt.")},
		{Family: "traffic_berlin", Description: text("Die A1 ist gesperrt.")},
		{Family: "nms_events", Description: text("null - null")},
	}
	s.translateSituations(WithMessageLanguage(context.Background(), "fr"), items)
	model, _ := translation.CacheModel("fr")
	if c.reads != 1 || c.got.lang != "fr" || c.got.model != model || len(c.got.keys) != 2 {
		t.Fatalf("read %d %+v", c.reads, c.got)
	}
	if r := items[0].Translation; r == nil || *r != (translation.Result{State: translation.Done, Lang: "fr", Text: "La A1 est fermée.", Machine: true}) {
		t.Errorf("hit %+v", r)
	}
	if r := items[1].Translation; r == nil || r.State != translation.Pending || r.Text != "" {
		t.Errorf("miss %+v", r)
	}
	for i := 2; i < len(items); i++ {
		if items[i].Translation != nil {
			t.Errorf("%d is left German: %+v", i, items[i].Translation)
		}
	}
	if len(f.jobs) != 1 || f.jobs[0] != (translation.Job{Key: translation.Key("Stau auf [1]."), Lang: "fr", Text: "Stau auf [1].", Slots: 1}) ||
		!slices.Equal(f.touched, []string{hit}) {
		t.Errorf("fill %+v touched %v", f.jobs, f.touched)
	}

	// Without a fill the cache is never read, a warm row neither: a miss is
	// none; the table's sentence is done, not machine-translated.
	none := &cacheFake{rows: map[string]string{hit: "La [1] est fermée."}}
	items = []roads.Situation{{Family: "nms_events", Description: text("Die A1 ist gesperrt.")}, {Family: "nms_events", Description: text("Stau.")}}
	translating(none, nil).translateSituations(WithMessageLanguage(context.Background(), "fr"), items)
	if r := items[0].Translation; r == nil || *r != (translation.Result{State: translation.None, Lang: "fr"}) {
		t.Errorf("no fill %+v", r)
	}
	if r := items[1].Translation; r == nil || *r != (translation.Result{State: translation.Done, Lang: "fr", Text: "Bouchon."}) || none.reads != 0 {
		t.Errorf("table %+v reads %d", r, none.reads)
	}
}

// Nothing is read when no language, German or a language not served is
// asked, without a cache, or without a note; a cache that cannot be read
// is read as empty and says so in the log: its misses are pending.
func TestNothingIsTranslatedWhenNotAsked(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"no language": context.Background(),
		"german":      WithMessageLanguage(context.Background(), "de"),
		"unserved":    WithMessageLanguage(context.Background(), "xx"),
	} {
		c := &cacheFake{}
		items := []roads.Situation{{Family: "nms_events", Description: text("Stau.")}}
		translating(c, &fillFake{}).translateSituations(ctx, items)
		if c.reads != 0 || items[0].Translation != nil {
			t.Errorf("%s: read %d, %+v", name, c.reads, items[0].Translation)
		}
	}
	fr := WithMessageLanguage(context.Background(), "fr")
	items := []roads.Situation{{Family: "nms_events", Description: text("Stau.")}}
	translating(nil, nil).translateSituations(fr, items)
	empty := []roads.Situation{{Family: "nms_events", Description: text("  ")}}
	c := &cacheFake{}
	translating(c, &fillFake{}).translateSituations(fr, empty)
	if items[0].Translation != nil || empty[0].Translation != nil || c.reads != 0 {
		t.Errorf("no cache %+v, empty text %+v read %d", items[0].Translation, empty[0].Translation, c.reads)
	}

	var logs bytes.Buffer
	f := &fillFake{}
	s := translating(&cacheFake{err: errors.New("down")}, f).WithLogger(slog.New(slog.NewJSONHandler(&logs, nil)))
	items = []roads.Situation{{Family: "nms_events", Description: text("Achtung, Tiere am Rastplatz.")}}
	s.translateSituations(fr, items)
	if r := items[0].Translation; r == nil || r.State != translation.Pending || len(f.jobs) == 0 || len(f.touched) != 0 ||
		!strings.Contains(logs.String(), `"kind":"translation_read_failed"`) {
		t.Errorf("unreadable %+v %+v %s", items[0].Translation, f.jobs, logs.String())
	}
}

// Along a motorway every author of a message must permit it: its family
// and the publisher a relay names.
func TestAlongEveryAuthorMustPermitTheTranslation(t *testing.T) {
	s := translating(&cacheFake{}, &fillFake{})
	m := &roads.Messages{Items: []roads.AlongMessage{
		{Family: "nms_events", Author: "polizei_hamburg_lms", Detail: text("Stau.")},
		{Family: "nms_events", Author: "other", Detail: text("Stau.")},
		{Family: "nms_events", Author: "nms_events", Detail: text("Stau.")},
		{Family: "nms_events"},
		{Family: "traffic_bw", Author: "traffic_bw", Detail: text("Stau.")},
	}}
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), m)
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), nil)
	got := make([]bool, len(m.Items))
	for i, v := range m.Items {
		got[i] = v.Translation != nil
	}
	if !slices.Equal(got, []bool{true, false, true, false, false}) {
		t.Errorf("translated %v", got)
	}
}

// The names of a message's card row are masked, never translated: a
// situation's road, the stretch its title names and the direction its
// subtitle signs; a message along a motorway those of its NoteRow.
func TestTheRowsNamesAreMasked(t *testing.T) {
	f := &fillFake{}
	s := translating(&cacheFake{}, f)
	ctx := WithMessageLanguage(context.Background(), "en")
	items := []roads.Situation{
		{Family: "nms_events", Road: text("A4"), Headline: "A4 | Bad Hersfeld - Kirchheim Süd", Subtitle: text("Erfurt -> Kassel"),
			Description: text("Gefahr bei Bad Hersfeld und Kirchheim Süd Richtung Kassel in Niederaula.")},
	}
	s.translateSituations(ctx, items)
	s.translateAlong(ctx, &roads.Messages{Items: []roads.AlongMessage{
		{Family: "nms_events", Author: "nms_events", NoteRow: translation.Row{Section: "Rastplatz Ost"}, Detail: text("Achtung bei Wildeck am Rastplatz Ost.")},
	}})
	var got []string
	for _, j := range f.jobs {
		got = append(got, j.Text)
	}
	if !slices.Equal(got, []string{"Gefahr bei [1] und [2] Richtung [3] in Niederaula.", "Achtung bei Wildeck am [1]."}) {
		t.Errorf("masked %q", got)
	}
}
