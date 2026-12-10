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
	lang, model                  string
	keys, families, untranslated []string
}

type cacheFake struct {
	rows    map[string]string
	allowed []string
	err     error
	reads   int
	got     cacheAsked
}

func (c *cacheFake) Translations(_ context.Context, lang, model string, keys, families, untranslated []string) (map[string]string, []string, error) {
	c.reads++
	c.got = cacheAsked{lang, model, keys, families, untranslated}
	if c.err != nil {
		return nil, nil, c.err
	}
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := c.rows[k]; ok {
			out[k] = v
		}
	}
	return out, c.allowed, nil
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
	return New(repos, Settings{UntranslatedFamilies: []string{"bw"}}, time.Now)
}

func text(s string) *string { return &s }

// A message is translated only in a language other than German asked, from
// a family that may be translated: done from the cache, pending with its
// missing sentences handed to the fill, the rows read touched, in one read.
func TestTheMessagesAreTranslatedFromTheCacheInOneRead(t *testing.T) {
	hit := translation.Key("Die A1 ist gesperrt.")
	c := &cacheFake{rows: map[string]string{hit: "La A1 est fermée."}, allowed: []string{"r1", "relay"}}
	f := &fillFake{}
	s := translating(c, f)
	items := []roads.Situation{
		{Family: "r1", Description: text("Die A1 ist gesperrt.")},
		{Family: "r1", Description: text("Die A1 ist gesperrt. Stau auf 5 km.")},
		{Family: "r2", Description: text("Die A1 ist gesperrt.")},
		{Family: "r1"},
	}
	s.translateSituations(WithMessageLanguage(context.Background(), "fr"), items)
	model, _ := translation.CacheModel("fr")
	if c.reads != 1 || c.got.lang != "fr" || c.got.model != model || len(c.got.keys) != 2 ||
		!slices.Equal(c.got.families, []string{"r1", "r2"}) || !slices.Equal(c.got.untranslated, []string{"bw"}) {
		t.Fatalf("read %d %+v", c.reads, c.got)
	}
	if r := items[0].Translation; r == nil || *r != (translation.Result{State: translation.Done, Lang: "fr", Text: "La A1 est fermée.", Machine: true}) {
		t.Errorf("hit %+v", r)
	}
	if r := items[1].Translation; r == nil || r.State != translation.Pending || r.Text != "" {
		t.Errorf("miss %+v", r)
	}
	if items[2].Translation != nil || items[3].Translation != nil {
		t.Errorf("a family not permitted or no text is left German: %+v %+v", items[2].Translation, items[3].Translation)
	}
	if len(f.jobs) != 1 || f.jobs[0] != (translation.Job{Key: translation.Key("Stau auf 5 km."), Lang: "fr", Text: "Stau auf 5 km."}) ||
		!slices.Equal(f.touched, []string{hit}) {
		t.Errorf("fill %+v touched %v", f.jobs, f.touched)
	}

	// Without a fill a miss is none; nothing is touched.
	none := translating(&cacheFake{allowed: []string{"r1"}}, nil)
	items = []roads.Situation{{Family: "r1", Description: text("Stau.")}}
	none.translateSituations(WithMessageLanguage(context.Background(), "fr"), items)
	if r := items[0].Translation; r == nil || *r != (translation.Result{State: translation.None, Lang: "fr"}) {
		t.Errorf("no fill %+v", r)
	}
}

// Nothing is read when no language, German or a language not served is
// asked, without a cache, or without text; a cache that cannot be read
// leaves the German and says so in the log.
func TestNothingIsTranslatedWhenNotAsked(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"no language": context.Background(),
		"german":      WithMessageLanguage(context.Background(), "de"),
		"unserved":    WithMessageLanguage(context.Background(), "xx"),
	} {
		c := &cacheFake{allowed: []string{"r1"}}
		items := []roads.Situation{{Family: "r1", Description: text("Stau.")}}
		translating(c, nil).translateSituations(ctx, items)
		if c.reads != 0 || items[0].Translation != nil {
			t.Errorf("%s: read %d, %+v", name, c.reads, items[0].Translation)
		}
	}
	fr := WithMessageLanguage(context.Background(), "fr")
	items := []roads.Situation{{Family: "r1", Description: text("Stau.")}}
	translating(nil, nil).translateSituations(fr, items)
	empty := []roads.Situation{{Family: "r1", Description: text("  ")}}
	c := &cacheFake{allowed: []string{"r1"}}
	translating(c, nil).translateSituations(fr, empty)
	if items[0].Translation != nil || empty[0].Translation != nil || c.reads != 0 {
		t.Errorf("no cache %+v, empty text %+v read %d", items[0].Translation, empty[0].Translation, c.reads)
	}

	var logs bytes.Buffer
	s := translating(&cacheFake{err: errors.New("down")}, &fillFake{}).WithLogger(slog.New(slog.NewJSONHandler(&logs, nil)))
	items = []roads.Situation{{Family: "r1", Description: text("Stau.")}}
	s.translateSituations(fr, items)
	if items[0].Translation != nil || !strings.Contains(logs.String(), `"kind":"translation_read_failed"`) {
		t.Errorf("unreadable %+v %s", items[0].Translation, logs.String())
	}
}

// Along a motorway every family that wrote a message must permit it: its
// own and the publisher a relay names.
func TestAlongEveryAuthorMustPermitTheTranslation(t *testing.T) {
	c := &cacheFake{allowed: []string{"own", "relay"}}
	s := translating(c, &fillFake{})
	m := &roads.Messages{Items: []roads.AlongMessage{
		{Family: "own", Author: "relay", Detail: text("Stau.")},
		{Family: "own", Author: "other", Detail: text("Stau.")},
		{Family: "own", Author: "own", Detail: text("Stau.")},
		{Family: "own"},
	}}
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), m)
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), nil)
	if !slices.Equal(c.got.families, []string{"own", "relay", "other"}) {
		t.Errorf("families %v", c.got.families)
	}
	got := []bool{m.Items[0].Translation != nil, m.Items[1].Translation != nil, m.Items[2].Translation != nil, m.Items[3].Translation != nil}
	if !slices.Equal(got, []bool{true, false, true, false}) {
		t.Errorf("translated %v", got)
	}
}
