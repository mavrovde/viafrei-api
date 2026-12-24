package features

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

type cacheAsked struct {
	lang, model string
	keys        []string
}

type cacheFake struct {
	rows      map[string]string
	err       error
	reads     int
	got       cacheAsked
	streets   map[string]string
	streetErr error
	asked     [][]string
	at        []geo.Point
	maxM      float64
	// news are the new messages, newsErr their read's error, and newOf,
	// newSince and newLimit what was asked of it.
	news     []roads.Situation
	newsErr  error
	newOf    []string
	newSince time.Duration
	newLimit int
}

func (c *cacheFake) StreetsNear(_ context.Context, keys []string, at []geo.Point, maxM float64) (map[string]string, error) {
	c.asked, c.at, c.maxM = append(c.asked, keys), at, maxM
	if c.streetErr != nil {
		return nil, c.streetErr
	}
	out := map[string]string{}
	for _, k := range keys {
		if v, ok := c.streets[k]; ok {
			out[k] = v
		}
	}
	return out, nil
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

func (c *cacheFake) NewMessages(_ context.Context, families []string, now, since time.Time, limit int) ([]roads.Situation, error) {
	c.newOf, c.newSince, c.newLimit = families, now.Sub(since), limit
	return slices.Clone(c.news), c.newsErr
}

type fillFake struct {
	jobs      []translation.Job
	touched   []string
	langs     []string
	early     []translation.Job
	renewed   []translation.Job
	handOvers int
}

func (f *fillFake) Early(langs []string, jobs []translation.Job) {
	f.langs, f.early = langs, jobs
	f.handOvers++
}

func (f *fillFake) Enqueue(j translation.Job) translate.Result {
	f.jobs = append(f.jobs, j)
	return translate.Queued
}

func (f *fillFake) Renew(j translation.Job) { f.renewed = append(f.renewed, j) }

func (f *fillFake) Touch(_, _ string, keys []string) { f.touched = append(f.touched, keys...) }

func translating(c *cacheFake, f TranslationFill) *Service {
	repos := Repositories{TranslationFill: f}
	if c != nil {
		repos.Translations = c
	}
	return New(repos, Settings{StreetNearM: 150, StreetReads: 2}, time.Now)
}

func text(s string) *string { return &s }

// A message is translated only in a language other than German asked, from
// a source whose licence permits it and whose facts do not leave it
// untranslated: done from the cache, its names filled back into the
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
		{Family: "traffic_kassel", Description: text("Die A1 ist gesperrt.")},
		{Family: "traffic_kassel", Description: text("Die A1 ist gesperrt. Stau auf 5 km.")},
		{Family: "traffic_bw", Description: text("Die A1 ist gesperrt.")},
		{Family: "traffic_kassel"},
		{Family: roads.MotorwayFamily, Description: text("Die A1 ist gesperrt.")},
		{Family: "left_untranslated", Description: text("Die A1 ist gesperrt.")},
		{Family: "traffic_kassel", Description: text("null - null")},
	}
	s.translateSituations(WithMessageLanguage(context.Background(), "fr"), items, "")
	model, _ := translation.CacheModel("fr")
	if c.reads != 1 || c.got.lang != "fr" || c.got.model != model || len(c.got.keys) != 2 {
		t.Fatalf("read %d %+v", c.reads, c.got)
	}
	if r := items[0].Translation; r == nil || !reflect.DeepEqual(*r, translation.Result{State: translation.Done, Lang: "fr", Text: "La A1 est fermée.", Machine: true, Terms: []string{}}) {
		t.Errorf("hit %+v", r)
	}
	if r := items[1].Translation; r == nil || r.State != translation.Pending || r.Text != "" || !slices.Equal(r.Terms, []string{"bouchon"}) || !r.LeftOut {
		t.Errorf("miss %+v", r)
	}
	for i := 2; i < len(items); i++ {
		if items[i].Translation != nil {
			t.Errorf("%d is left German: %+v", i, items[i].Translation)
		}
	}
	if len(f.jobs) != 1 || !reflect.DeepEqual(f.jobs[0], translation.Job{Key: translation.Key("[1] auf [2]."), Lang: "fr", Text: "[1] auf [2].", Slots: 2,
		Kinds: []translation.SlotKind{translation.SlotTerm, translation.SlotMeasure}, Rank: translation.RankSafety}) ||
		!slices.Equal(f.touched, []string{hit}) {
		t.Errorf("fill %+v touched %v", f.jobs, f.touched)
	}

	// Without a fill the cache is never read, a warm row neither: a miss is
	// none; the table's sentence is done, not machine-translated.
	none := &cacheFake{rows: map[string]string{hit: "La [1] est fermée."}}
	items = []roads.Situation{{Family: "traffic_kassel", Description: text("Die A1 ist gesperrt.")}, {Family: "traffic_kassel", Description: text("Stau.")}}
	translating(none, nil).translateSituations(WithMessageLanguage(context.Background(), "fr"), items, "")
	if r := items[0].Translation; r == nil || !reflect.DeepEqual(*r, translation.Result{State: translation.None, Lang: "fr", Terms: []string{}, LeftOut: true}) {
		t.Errorf("no fill %+v", r)
	}
	if r := items[1].Translation; r == nil || !reflect.DeepEqual(*r, translation.Result{State: translation.Done, Lang: "fr", Text: "Bouchon.", Terms: []string{"bouchon"}}) || none.reads != 0 {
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
		items := []roads.Situation{{Family: "traffic_kassel", Description: text("Stau.")}}
		translating(c, &fillFake{}).translateSituations(ctx, items, "")
		if c.reads != 0 || items[0].Translation != nil {
			t.Errorf("%s: read %d, %+v", name, c.reads, items[0].Translation)
		}
	}
	fr := WithMessageLanguage(context.Background(), "fr")
	items := []roads.Situation{{Family: "traffic_kassel", Description: text("Stau.")}}
	translating(nil, nil).translateSituations(fr, items, "")
	empty := []roads.Situation{{Family: "traffic_kassel", Description: text("  ")}}
	c := &cacheFake{}
	translating(c, &fillFake{}).translateSituations(fr, empty, "")
	if items[0].Translation != nil || empty[0].Translation != nil || c.reads != 0 {
		t.Errorf("no cache %+v, empty text %+v read %d", items[0].Translation, empty[0].Translation, c.reads)
	}

	var logs bytes.Buffer
	f := &fillFake{}
	s := translating(&cacheFake{err: errors.New("down")}, f).WithLogger(slog.New(slog.NewJSONHandler(&logs, nil)))
	items = []roads.Situation{{Family: "traffic_kassel", Description: text("Achtung, Tiere am Rastplatz.")}}
	s.translateSituations(fr, items, "")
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
		{Family: "traffic_kassel", Author: "polizei_hamburg_lms", Origins: []string{"polizei_hamburg_lms"}, Detail: text("Stau.")},
		{Family: "traffic_kassel", Author: "polizei_hamburg_lms", Origins: []string{"polizei_hamburg_lms", "other"}, Detail: text("Stau.")},
		{Family: "traffic_kassel", Author: "traffic_kassel", Detail: text("Stau.")},
		{Family: "traffic_kassel"},
		{Family: "traffic_bw", Author: "traffic_bw", Detail: text("Stau.")},
	}}
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), m, nil)
	s.translateAlong(WithMessageLanguage(context.Background(), "fr"), nil, nil)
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
// subtitle signs; a message along a motorway those of its NoteRow. A
// safety glossary word (Gefahr) is masked too, filled back term by term.
func TestTheRowsNamesAreMasked(t *testing.T) {
	f := &fillFake{}
	s := translating(&cacheFake{}, f)
	ctx := WithMessageLanguage(context.Background(), "en")
	items := []roads.Situation{
		{Family: "traffic_kassel", Road: text("A97"), Headline: "A97 | Bad Musterau - Testheim Süd", Subtitle: text("Erfurt -> Kassel"),
			Description: text("Gefahr bei Bad Musterau und Testheim Süd Richtung Kassel in Niederaula.")},
	}
	s.translateSituations(ctx, items, "")
	s.translateAlong(ctx, &roads.Messages{Items: []roads.AlongMessage{
		{Family: "traffic_kassel", Author: "traffic_kassel", NoteRow: translation.Row{Section: "Rastplatz Ost"}, Detail: text("Achtung bei Wildeck am Rastplatz Ost.")},
	}}, nil)
	var got []string
	for _, j := range f.jobs {
		got = append(got, j.Text)
	}
	if !slices.Equal(got, []string{"[1] bei [2] und [3] Richtung [4] in [5].", "Achtung bei [1] am [2]."}) {
		t.Errorf("masked %q", got)
	}
}

// A message along a motorway with no road and no place words of its own,
// at a point, is named by its nearest street, as the platform's road card
// names it: the street is masked in its note. The first StreetReads such
// messages planned are read, in one read, within StreetNearM; none when no
// translation is asked, and none when the read fails (said in the log).
func TestTheNearestStreetIsMasked(t *testing.T) {
	at := &geo.Point{Lat: 51.3, Lon: 9.5}
	items := func() *roads.Messages {
		return &roads.Messages{Items: []roads.AlongMessage{
			{Family: "traffic_bw", Author: "traffic_bw", StreetAt: at, Detail: text("Gesperrt am Rosenhang.")},
			{Family: "traffic_kassel", Author: "traffic_kassel", StreetAt: at, Detail: text("Gesperrt am Rosenhang.")},
			{Family: "traffic_kassel", Author: "traffic_kassel", Detail: text("Achtung am Rosenhang.")},
			{Family: "traffic_kassel", Author: "traffic_kassel", StreetAt: at, NoteRow: translation.Row{Road: "B7"}, Detail: text("Stau am Rosenhang.")},
			{Family: "traffic_kassel", Author: "traffic_kassel", StreetAt: at, Detail: text("Glätte am Rosenhang.")},
		}}
	}
	c := &cacheFake{streets: map[string]string{"1": "Rosenhang", "3": "Rosenhang", "4": "Rosenhang"}}
	f := &fillFake{}
	translating(c, f).translateAlong(WithMessageLanguage(context.Background(), "en"), items(), nil)
	var got []string
	for _, j := range f.jobs {
		got = append(got, j.Text)
	}
	if len(c.asked) != 1 || !slices.Equal(c.asked[0], []string{"1", "3"}) || c.maxM != 150 || c.at[0] != *at ||
		!slices.Equal(got, []string{"Gesperrt am [1].", "Achtung am Rosenhang.", "[1] am Rosenhang.", "[1] am Rosenhang."}) {
		t.Errorf("asked %v within %v, jobs %q", c.asked, c.maxM, got)
	}

	german := &cacheFake{}
	translating(german, &fillFake{}).translateAlong(WithMessageLanguage(context.Background(), "de"), items(), nil)
	none := &cacheFake{}
	translating(none, &fillFake{}).translateAlong(WithMessageLanguage(context.Background(), "en"), &roads.Messages{Items: []roads.AlongMessage{{Family: "traffic_kassel", Author: "traffic_kassel", Detail: text("Stau.")}}}, nil)
	if len(german.asked) != 0 || len(none.asked) != 0 {
		t.Errorf("read without a translation asked %v, without an ask %v", german.asked, none.asked)
	}

	var logs bytes.Buffer
	f = &fillFake{}
	failing := &cacheFake{streetErr: errors.New("down")}
	translating(failing, f).WithLogger(slog.New(slog.NewJSONHandler(&logs, nil))).translateAlong(WithMessageLanguage(context.Background(), "en"), items(), nil)
	if len(f.jobs) == 0 || f.jobs[0].Text != "Gesperrt am Rosenhang." || !strings.Contains(logs.String(), `"kind":"translation_street_read_failed"`) {
		t.Errorf("failed read: jobs %+v, log %s", f.jobs, logs.String())
	}
}

// A situation list names as the platform's road card on the page of the
// place asked: the page's place is masked, and a traffic message with no
// road and no place words asks the street near its point; a city
// roadwork, which the card lists in its own block, is not translated.
func TestASituationListNamesThePageAndTheStreet(t *testing.T) {
	at := &geo.Point{Lat: 51.3, Lon: 9.5}
	items := []roads.Situation{
		{Family: "traffic_kassel", Description: text("Gesperrt am Rosenhang."), Note: roads.SituationNote{At: at}},
		{Family: "traffic_kassel", Description: text("Gesperrt in Hainholz.")},
		{ID: "roadworks:traffic_kassel:1", Family: "traffic_kassel", Headline: "Kanalbau: Neue Gasse", PlaceText: text("Am Rosenhang, Mitte"), Description: text("Vollsperrung, Zufahrt Am Rosenhang frei.")},
	}
	c := &cacheFake{streets: map[string]string{"0": "Rosenhang"}}
	f := &fillFake{}
	translating(c, f).translateSituations(WithMessageLanguage(context.Background(), "en"), items, "Hainholz")
	var got []string
	for _, j := range f.jobs {
		got = append(got, j.Text)
	}
	if len(c.asked) != 1 || !slices.Equal(c.asked[0], []string{"0"}) || c.at[0] != *at ||
		!slices.Equal(got, []string{"Gesperrt am [1].", "Gesperrt in [1].", "[1], Zufahrt [2] frei.", "Kanalbau: [1]"}) || items[2].Translation == nil || items[2].TitleTranslation == nil || items[0].TitleTranslation != nil ||
		f.jobs[2].Rank >= f.jobs[0].Rank || f.jobs[3].Rank != translation.RankBeside {
		t.Errorf("asked %v, jobs %q, a city roadwork %+v", c.asked, got, items[2].Translation)
	}
}

// Two motorways with the same phrase hand the fill one sentence: the places
// are the template table's (#105 E1), also where the answered text has lost
// the publisher's line breaks (the messages along a motorway) and the lines
// are read beside it. Before, each place was a sentence of its own, shown
// pending until the machine had answered it.
func TestAPhraseIsPendingOnceForEveryPlace(t *testing.T) {
	const one, two = "A70 Schweinfurt/Werneck Richtung Bamberg\nzwischen Haßfurt und Knetzgau\nHang abgerutscht",
		"A3 Nürnberg Richtung Passau\nzwischen Straubing und Bogen\nHang abgerutscht"
	key := translation.Key("Hang abgerutscht")
	ctx := WithMessageLanguage(context.Background(), "en")
	situations := func(s *Service) []*translation.Result {
		items := []roads.Situation{{Family: "traffic_kassel", Description: text(one)}, {Family: "traffic_kassel", Description: text(two)}}
		s.translateSituations(ctx, items, "")
		return []*translation.Result{items[0].Translation, items[1].Translation}
	}
	along := func(s *Service) []*translation.Result {
		flat := func(v string) *string { return text(strings.ReplaceAll(v, "\n", " ")) }
		m := &roads.Messages{Items: []roads.AlongMessage{
			{Family: "traffic_kassel", Author: "traffic_kassel", Detail: flat(one), DetailLines: text(one)},
			{Family: "traffic_kassel", Author: "traffic_kassel", Detail: flat(two), DetailLines: text(two)}}}
		s.translateAlong(ctx, m, nil)
		return []*translation.Result{m.Items[0].Translation, m.Items[1].Translation}
	}
	for name, answer := range map[string]func(*Service) []*translation.Result{"situations": situations, "along": along} {
		f := &fillFake{}
		answer(translating(&cacheFake{}, f))
		for _, j := range f.jobs {
			if !reflect.DeepEqual(j, translation.Job{Key: key, Lang: "en", Text: "Hang abgerutscht", Rank: translation.RankMessage}) {
				t.Errorf("%s: asked %+v", name, j)
			}
		}
		if len(f.jobs) != 2 {
			t.Errorf("%s: %d sentences pending, one for each message", name, len(f.jobs))
		}
		f = &fillFake{}
		got := answer(translating(&cacheFake{rows: map[string]string{key: "slope slipped"}}, f))
		for i, want := range []string{"A70 Schweinfurt/Werneck towards Bamberg between Haßfurt and Knetzgau: slope slipped",
			"A3 Nürnberg towards Passau between Straubing and Bogen: slope slipped"} {
			if got[i] == nil || got[i].State != translation.Done || got[i].Text != want || !got[i].Machine {
				t.Errorf("%s: %+v, want %q", name, got[i], want)
			}
		}
		if len(f.jobs) != 0 {
			t.Errorf("%s: %+v asked although held", name, f.jobs)
		}
	}
}

// A message translated as one text before its phrases were read one by one
// keeps that translation while a phrase is not held, and the phrase waits
// behind what readers wait for (#105 E1). Once all its phrases are held, they
// are its answer.
func TestATranslationHeldFromBeforeIsAnsweredUntilThePhrasesAre(t *testing.T) {
	const note = "A70 Schweinfurt/Werneck Richtung Bamberg\nzwischen Haßfurt und Knetzgau\nHang abgerutscht"
	ctx := WithMessageLanguage(context.Background(), "en")
	before := map[string]string{}
	rows, _ := roads.SituationNotes([]roads.Situation{{Family: "traffic_kassel", Description: text(note)}}, "")
	for _, k := range translation.TextPlanOf(*roads.NoteOf(text(note)), "en", translation.NamesOf(rows[0])).Sentences {
		before[k.Key] = "held from before: " + k.Masked.Text
	}
	if len(before) != 1 {
		t.Fatalf("%d keys of the whole text", len(before))
	}
	ask := func() (*translation.Result, *fillFake) {
		f := &fillFake{}
		items := []roads.Situation{{Family: "traffic_kassel", Description: text(note)}}
		translating(&cacheFake{rows: before}, f).translateSituations(ctx, items, "")
		return items[0].Translation, f
	}
	if r, f := ask(); r.State != translation.Done || !strings.HasPrefix(r.Text, "held from before: A70 ") || !r.Machine || len(f.jobs) != 0 || len(f.renewed) != 1 || f.renewed[0].Text != "Hang abgerutscht" {
		t.Errorf("held as one text: %+v, %d asked", r, len(f.jobs))
	}
	before[translation.Key("Hang abgerutscht")] = "slope slipped"
	if r, f := ask(); r.State != translation.Done || !strings.HasSuffix(r.Text, ": slope slipped") || len(f.renewed) != 0 {
		t.Errorf("held by phrases too: %+v, %d asked anew", r, len(f.renewed))
	}
}

// TestATranslationHeldUnderTheOldMaskingIsShown: a sentence whose key is new,
// because its town is a placeholder now, shows the translation held with the
// town as a word, and is handed over to be renewed; not when nobody sees the
// answer, nor when a sentence of it can never be translated, nor when one of
// its sentences is held in no way.
func TestATranslationHeldUnderTheOldMaskingIsShown(t *testing.T) {
	const old, now = "Bauzaun bei Melle.", "Bauzaun bei [1]."
	// more towns than a translation can carry placeholders for, held as words
	over := "Hang bei " + strings.Repeat("Ulm,", translation.MaxSlots) + "Ulm."
	rows := map[string]string{translation.Key(old): "Fence near Melle.", translation.Key(over): "Slope."}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx            context.Context
		note           string
		state          translation.State
		shown          string
		renewed, asked []string
	}{
		"held":                {context.Background(), old, translation.Done, "Fence near Melle.", []string{now}, nil},
		"half":                {context.Background(), old + " Hang rutscht.", translation.Pending, "", nil, []string{now, "Hang rutscht."}},
		"gone":                {ended, old, translation.Pending, "", nil, nil},
		"gone after the read": {ended, old, translation.Done, "Fence near Melle.", nil, nil},
		"too many":            {context.Background(), old + " " + over, translation.Done, "Fence near Melle. Slope.", nil, nil},
	} {
		f := &fillFake{}
		cache := &cacheFake{rows: rows}
		if name == "gone" {
			cache.err = context.Canceled
		}
		at := &geo.Point{Lat: 51.3, Lon: 9.5}
		items := []roads.Situation{{Family: "traffic_kassel", Description: &c.note, Location: at}}
		translating(cache, f).translateSituations(WithMessageLanguage(c.ctx, "en"), items, "")
		texts := func(jobs []translation.Job) (out []string) {
			for _, j := range jobs {
				out = append(out, j.Text)
			}
			return out
		}
		if r := items[0].Translation; r == nil || r.State != c.state || r.Text != c.shown || !slices.Equal(texts(f.renewed), c.renewed) || !slices.Equal(texts(f.jobs), c.asked) {
			t.Errorf("%s: %+v, renewed %q, asked %q", name, r, texts(f.renewed), texts(f.jobs))
		}
		for _, j := range f.renewed {
			if *j.At != translation.Point(*at) || j.Rank != translation.RankMessage {
				t.Errorf("%s: renewed without its point or rank: %+v", name, j)
			}
		}
	}
	// two texts, each held
	f := &fillFake{}
	m := translation.Message{Text: old + "\n" + "Hang bei Melle", Under: "Hang bei Melle", Family: "traffic_kassel"}
	rows[translation.Key("Hang bei Melle")] = "Slope near Melle"
	got := translating(&cacheFake{rows: rows}, f).translate(WithMessageLanguage(context.Background(), "en"), []translation.Message{m})[0]
	if got.State != translation.Done || got.Text != "Fence near Melle.\nSlope near Melle" || len(f.renewed) != 2 {
		t.Errorf("two texts: %+v, %d renewed", got, len(f.renewed))
	}
}

// The works of the newer city store are translated as a traffic message is:
// the street their description leads with is a name, never translated, and
// asks no street read; a missing sentence goes to the fill, and a cached one
// answers with the street as published.
func TestACityWorkOfTheNewerStoreIsTranslated(t *testing.T) {
	const place = "Harpener Hellweg zwischen Castroper Hellweg und Geisental"
	work := func() []roads.Situation {
		return []roads.Situation{{ID: "roadworks:bochum-baustellen:12/2026", Family: "bochum-baustellen", Headline: "Kanalbau",
			Description: text(place + " · Aufbau einer Behelfsampel"),
			Note:        roads.SituationNote{At: &geo.Point{Lat: 51.5, Lon: 7.27}, PlaceWords: text(place)}}}
	}
	ctx := WithMessageLanguage(context.Background(), "en")
	c, f := &cacheFake{}, &fillFake{}
	items := work()
	translating(c, f).translateSituations(ctx, items, "Bochum")
	if len(f.jobs) != 2 || f.jobs[1].Text != "Kanalbau" || f.jobs[0].Rank != translation.RankBeside || strings.Contains(f.jobs[0].Text, "Hellweg") || strings.Contains(f.jobs[0].Text, "Geisental") ||
		!strings.Contains(f.jobs[0].Text, "Behelfsampel") || len(c.asked) != 0 || items[0].Translation == nil || items[0].Translation.State != translation.Pending {
		t.Fatalf("jobs %+v, streets asked %v, translation %+v", f.jobs, c.asked, items[0].Translation)
	}
	c = &cacheFake{rows: map[string]string{f.jobs[0].Key: strings.Replace(f.jobs[0].Text, "Aufbau einer Behelfsampel", "temporary traffic lights set up", 1)}}
	items = work()
	translating(c, &fillFake{}).translateSituations(ctx, items, "Bochum")
	if tr := items[0].Translation; tr == nil || tr.State != translation.Done || !tr.Machine || !strings.Contains(tr.Text, "Harpener Hellweg") ||
		!strings.Contains(tr.Text, "Geisental") || !strings.Contains(tr.Text, "temporary traffic lights set up") {
		t.Errorf("translation %+v", tr)
	}
}

// A translated text of a family under DL-DE BY 2.0 is credited with the line
// that says it was translated; an untranslated or still pending one keeps the
// family's own line; without such a line the text stays German. A family
// whose licence asks nothing keeps its line and its translation.
func TestATranslatedTextStatesTheChangeInItsCredit(t *testing.T) {
	const own, changed = "Baustellen: Norderstedt", "Baustellen: Norderstedt, Text maschinell übersetzt"
	fams := func(notes ...provenance.Note) []provenance.Family {
		return []provenance.Family{
			{Source: access.Source{Family: "bochum-baustellen", AttributionText: "Bochum"}},
			{Source: access.Source{Family: "norderstedt-baustellen", AttributionText: own}, Notes: notes},
		}
	}
	line := provenance.Note{Kind: provenance.TranslatedCredit, Text: changed}
	for name, c := range map[string]struct {
		fams  []provenance.Family
		state translation.State
		want  string
		shown bool
	}{
		"done":         {fams(line), translation.Done, changed, true},
		"pending":      {fams(line), translation.Pending, own, true},
		"no line":      {fams(), translation.Done, own, false},
		"not credited": {fams()[:1], translation.Done, "", false},
	} {
		items := []roads.Situation{
			{Family: "bochum-baustellen", Translation: &translation.Result{State: translation.Done}},
			{Family: "norderstedt-baustellen", Translation: &translation.Result{State: c.state}},
			{Family: "norderstedt-baustellen"},
		}
		creditTranslated(c.fams, items)
		got := ""
		if len(c.fams) > 1 {
			got = c.fams[1].Source.AttributionText
		}
		if got != c.want || c.fams[0].Source.AttributionText != "Bochum" || items[0].Translation == nil || (items[1].Translation != nil) != c.shown || items[2].Translation != nil {
			t.Errorf("%s: credit %q, items %+v", name, got, items)
		}
	}
	if len(provenance.Notes(fams(line), provenance.Condition))+len(provenance.Notes(fams(line), provenance.Purpose)) != 0 {
		t.Error("the translated credit is shown as a note")
	}
}

func (*fillFake) Mark() uint64 { return 0 }

func (*fillFake) Landed(uint64, string, []string) bool { return false }

// TestTheKindOfWorksIsASentenceOfItsOwn: the kind that stands under a work's
// name is no part of the name's sentence. The name is asked as it is without a
// kind, so a translation held of it is found again and a marker at its end is
// left out as always; the kind is asked once for all works.
func TestTheKindOfWorksIsASentenceOfItsOwn(t *testing.T) {
	const name, kind = "Hang abgerutscht an der Stadtbrücke - Lage-1", "Erneuerung an der Tragschicht"
	work := func(id, words string, kind *string) roads.Situation {
		return roads.Situation{ID: "s:" + id, Family: "roadworks_bast", Description: &words, Note: roads.SituationNote{WorksKind: kind}}
	}
	ask := func(held map[string]string, items ...roads.Situation) []string {
		f := &fillFake{}
		translating(&cacheFake{rows: held}, f).translateSituations(WithMessageLanguage(context.Background(), "en"), items, "")
		var out []string
		for _, j := range f.jobs {
			if !slices.Contains(out, j.Text) {
				out = append(out, j.Text)
			}
		}
		return out
	}
	alone := ask(nil, work("1", name, nil))
	if len(alone) != 1 || strings.Contains(alone[0], "Lage") {
		t.Fatalf("the name alone asks %q", alone)
	}
	if got, want := ask(nil, work("1", name+"\n"+kind, text(kind)), work("2", "Fahrbahn wird erneuert\n"+kind, text(kind))), []string{alone[0], kind, "Fahrbahn wird erneuert"}; !slices.Equal(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	items := []roads.Situation{work("1", name+"\n"+kind, text(kind))}
	translating(&cacheFake{rows: map[string]string{translation.Key(alone[0]): "slope slipped at the town bridge", translation.Key(kind): "renewal of the base course"}}, &fillFake{}).translateSituations(WithMessageLanguage(context.Background(), "en"), items, "")
	if r := items[0].Translation; r == nil || r.State != translation.Done || r.Text != "slope slipped at the town bridge\nrenewal of the base course" {
		t.Errorf("translated: %+v", r)
	}
	// a kind that says nothing, or a name that does, leaves the other
	for _, c := range [][2]string{{"Hang abgerutscht", "-"}, {"-", "Hang abgerutscht"}} {
		if got := ask(nil, work("1", c[0]+"\n"+c[1], &c[1])); !slices.Equal(got, []string{"Hang abgerutscht"}) {
			t.Errorf("%q asks %q", c, got)
		}
	}
	// words that do not end in the kind stated are one note, as published
	if got := ask(nil, work("1", "Hang abgerutscht", text(kind))); !slices.Equal(got, []string{"Hang abgerutscht"}) {
		t.Errorf("no kind under it: %q", got)
	}
}
