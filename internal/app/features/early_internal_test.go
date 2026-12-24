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

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// otherReads are the register's reads the pass does not make.
type otherReads = interface {
	Feeding(ctx context.Context, dataset provenance.Dataset, families []string) ([]string, error)
	SourceLegal(ctx context.Context, families []string) ([]provenance.Legal, error)
	TermsTexts(ctx context.Context, gates []string) ([]access.TermsText, error)
}

// earlyRegister is the source register of the pass: three families of
// roads, one of them held.
type earlyRegister struct {
	otherReads
	err     error
	credits []provenance.Family
	credErr error
}

func (r *earlyRegister) Register(context.Context) ([]access.Terms, error) {
	all := []access.UseClass{"consumer"}
	return []access.Terms{
		{Family: "traffic_kassel", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "left_untranslated", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "norderstedt-baustellen", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "traffic_sh", Domain: "roads", UseClasses: all, Version: "v1", HoldReason: "no_api_terms"},
	}, r.err
}

func (r *earlyRegister) Provenance(context.Context, []string, string) ([]provenance.Family, error) {
	return r.credits, r.credErr
}

var earlySite = access.Record{Audience: access.AudienceOwn, Plan: access.Plan{UseClass: "consumer", Scopes: []access.Scope{"roads:read"},
	Sources: []string{"traffic_kassel", "left_untranslated", "norderstedt-baustellen", "traffic_sh"}}}

var earlySet = EarlySettings{Languages: 2, Every: time.Millisecond, Window: 30 * time.Minute, Messages: 50, Memory: 6 * time.Hour}

// earlyService is a service whose cache holds news and whose readers asked
// for the languages langs, each once.
func earlyService(c *cacheFake, f *fillFake, r *earlyRegister, set EarlySettings, langs ...string) (*Service, *bytes.Buffer) {
	var log bytes.Buffer
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	s := New(Repositories{Register: r, Translations: c, TranslationFill: f},
		Settings{StreetNearM: 150, StreetReads: 2, Early: set}, func() time.Time { return at }).
		WithLogger(slog.New(slog.NewTextHandler(&log, nil)))
	for _, l := range langs {
		s.translateSituations(WithMessageLanguage(context.Background(), l), []roads.Situation{{Family: "traffic_kassel", Description: text("Achtung, Tiere am Rastplatz.")}}, "")
	}
	f.jobs, f.touched, c.reads = nil, nil, 0
	return s, &log
}

func message(id, family, words string) roads.Situation {
	return roads.Situation{ID: id, Family: family, Description: text(words), UpdatedAt: time.Date(2026, 12, 23, 11, 50, 0, 0, time.UTC)}
}

// asks are the jobs as language:text.
func asks(jobs []translation.Job) []string {
	var out []string
	for _, j := range jobs {
		out = append(out, j.Lang+":"+j.Text)
	}
	return out
}

// TestNewMessagesAreHandedOverBeforeTheyAreShown (#105 E1): the sentences
// the cache does not hold of the messages the site would list, in the
// languages the readers asked, the most asked first, are the ones an answer
// asks for; a source held is never read, one whose words may not be
// translated never handed over, and nothing is counted as shown or touched.
func TestNewMessagesAreHandedOverBeforeTheyAreShown(t *testing.T) {
	news := []roads.Situation{
		message("m:1:1", "traffic_kassel", "Achtung, Tiere am Rastplatz."),
		message("m:1:2", "traffic_kassel", "Die A1 ist gesperrt."),
		message("m:1:3", "left_untranslated", "Die A1 ruht."),
		{ID: "m:1:4", Family: "traffic_kassel"},
	}
	c := &cacheFake{news: news, rows: map[string]string{translation.Key("Die [1] ist gesperrt."): "La [1] est fermée."}}
	f := &fillFake{}
	s, _ := earlyService(c, f, &earlyRegister{}, earlySet, "en", "fr", "fr")
	if err := s.EarlyPass(context.Background(), earlySite); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.langs, []string{"fr", "en"}) || len(f.jobs) != 0 || len(f.touched) != 0 {
		t.Errorf("languages %v, shown %v, touched %v", f.langs, f.jobs, f.touched)
	}
	if !slices.Equal(c.newOf, []string{"left_untranslated", "norderstedt-baustellen", "traffic_kassel"}) || c.newSince != 30*time.Minute || c.newLimit != 50 {
		t.Errorf("read %v since %s, at most %d", c.newOf, c.newSince, c.newLimit)
	}
	// what an answer that shows the same messages asks for
	for _, l := range []string{"fr", "en"} {
		s.translateSituations(WithMessageLanguage(context.Background(), l), slices.Clone(news), "")
	}
	if got := asks(f.early); !slices.Equal(got, asks(f.jobs)) || len(got) != 2 || !strings.HasPrefix(got[0], "fr:") || !strings.HasPrefix(got[1], "en:") {
		t.Errorf("handed over %q, an answer asks %q", got, asks(f.jobs))
	}
}

// TestAMessageTranslatedIsNotPlannedAgain (#105 E1): once the cache holds a
// message in every language it is not looked up again until it changes; one
// with a sentence no translation could carry is not handed over.
func TestAMessageTranslatedIsNotPlannedAgain(t *testing.T) {
	c := &cacheFake{news: []roads.Situation{message("m:1:2", "traffic_kassel", "Die A1 ist gesperrt.")},
		rows: map[string]string{translation.Key("Die [1] ist gesperrt."): "La [1] est fermée."}}
	f := &fillFake{}
	s, _ := earlyService(c, f, &earlyRegister{}, earlySet, "fr")
	for pass, reads := range []int{1, 1, 2} {
		if pass == 2 {
			c.news[0].UpdatedAt = c.news[0].UpdatedAt.Add(time.Minute)
		}
		if err := s.EarlyPass(context.Background(), earlySite); err != nil || c.reads != reads || len(f.early) != 0 {
			t.Errorf("pass %d: %d reads, handed over %v, %v", pass, c.reads, f.early, err)
		}
	}
	c.news = []roads.Situation{message("m:1:5", "traffic_kassel", "Tiere. Sperrung auf "+strings.Repeat("A7,", translation.MaxSlots+1)+"dort.")}
	if err := s.EarlyPass(context.Background(), earlySite); err != nil || len(f.early) != 0 {
		t.Errorf("over the limit: handed over %v, %v", f.early, err)
	}
}

// TestTheStreetsOfAllNewMessagesAreRead (#105 E1): a message named by its
// nearest street is named so by the pass too, however many there are, in
// reads of at most Settings.StreetReads.
func TestTheStreetsOfAllNewMessagesAreRead(t *testing.T) {
	c := &cacheFake{streets: map[string]string{"0": "Lindenufer", "1": "Lindenufer"}}
	for _, id := range []string{"a", "b", "c"} {
		v := message("m:1:"+id, "traffic_kassel", "Am Lindenufer liegt Laub.")
		v.Note.At = &geo.Point{Lat: 54, Lon: 10}
		c.news = append(c.news, v)
	}
	f := &fillFake{}
	s, _ := earlyService(c, f, &earlyRegister{}, earlySet, "fr")
	if err := s.EarlyPass(context.Background(), earlySite); err != nil {
		t.Fatal(err)
	}
	if len(c.asked) != 2 || len(c.asked[0]) != 2 || len(c.asked[1]) != 1 {
		t.Errorf("street reads %v", c.asked)
	}
	for _, j := range f.early {
		if strings.Contains(j.Text, "Lindenufer") {
			t.Errorf("a street is asked as a word: %q", j.Text)
		}
	}
}

// TestATranslationThatCannotBeCreditedIsNotMade (#105 E1): a family whose
// licence asks for a changed credit is handed over only when it holds one.
func TestATranslationThatCannotBeCreditedIsNotMade(t *testing.T) {
	const family = "norderstedt-baustellen"
	credit := provenance.Family{Source: access.Source{Family: family}}
	stated := credit
	stated.Notes = []provenance.Note{{Kind: provenance.TranslatedCredit, Text: "changed"}}
	for _, k := range []struct {
		name    string
		credits []provenance.Family
		jobs    int
	}{{"with the credit", []provenance.Family{stated}, 1}, {"without", []provenance.Family{credit}, 0}, {"unknown", nil, 0}} {
		c := &cacheFake{news: []roads.Situation{message("m:9:1", family, "Achtung, Tiere am Rastplatz.")}}
		f := &fillFake{}
		s, _ := earlyService(c, f, &earlyRegister{credits: k.credits}, earlySet, "fr")
		if err := s.EarlyPass(context.Background(), earlySite); err != nil || len(f.early) != k.jobs {
			t.Errorf("%s: handed over %v, %v", k.name, f.early, err)
		}
	}
}

// TestAPassThatCannotReadHandsNothingOver (#105 E1): whatever cannot be
// read, the sentences handed over before are taken back, for one of them may
// be of a source held since, and the error is answered.
func TestAPassThatCannotReadHandsNothingOver(t *testing.T) {
	failed := errors.New("storage down")
	stated := []roads.Situation{message("m:9:1", "norderstedt-baustellen", "Achtung, Tiere am Rastplatz.")}
	for name, k := range map[string]struct {
		c   cacheFake
		r   earlyRegister
		key access.Record
	}{
		"the register":     {r: earlyRegister{err: failed}, key: earlySite},
		"no family":        {key: access.Record{Plan: access.Plan{UseClass: "consumer"}}},
		"the messages":     {c: cacheFake{newsErr: failed}, key: earlySite},
		"a held source's":  {c: cacheFake{news: []roads.Situation{message("m:1:1", "traffic_sh", "Laub.")}}, key: earlySite},
		"the credits":      {c: cacheFake{news: stated}, r: earlyRegister{credErr: failed}, key: earlySite},
		"the cached lines": {c: cacheFake{news: []roads.Situation{message("m:1:1", "traffic_kassel", "Achtung, Tiere am Rastplatz.")}}, key: earlySite},
	} {
		f := &fillFake{}
		s, _ := earlyService(&k.c, f, &k.r, earlySet, "fr")
		if name == "the cached lines" {
			k.c.err = failed
		}
		f.early = []translation.Job{{Key: "before"}}
		if err := s.EarlyPass(context.Background(), k.key); err == nil {
			t.Errorf("%s: no error", name)
		}
		s.earlyOnce(context.Background(), earlyKeys{key: &k.key, done: func() {}}, "site")
		if len(f.early) != 0 || f.handOvers != 1 {
			t.Errorf("%s: still handed over %v", name, f.early)
		}
	}
}

// TestAKeyThatCannotBeReadTakesTheHandOverBack (#105 E1): a pass whose key
// cannot be read, or that panics, leaves nothing of the hand-over before in
// the queue, for one of its sources may be held since.
func TestAKeyThatCannotBeReadTakesTheHandOverBack(t *testing.T) {
	for name, keys := range map[string]earlyKeys{"no key": {err: errors.New("down")}, "a panic": {panic: true}} {
		f := &fillFake{}
		s, _ := earlyService(&cacheFake{}, f, &earlyRegister{}, earlySet, "fr")
		f.early = []translation.Job{{Key: "before"}}
		keys.done = func() {}
		s.earlyOnce(context.Background(), keys, "site")
		if len(f.early) != 0 || f.handOvers != 1 {
			t.Errorf("%s: still handed over %v", name, f.early)
		}
	}
}

// TestAFullReadIsSaid (#105 E1): a pass that reads as many messages as it may
// says that older ones wait.
func TestAFullReadIsSaid(t *testing.T) {
	set := earlySet
	set.Messages = 1
	s, log := earlyService(&cacheFake{news: []roads.Situation{message("m:1:1", "traffic_kassel", "Laub.")}}, &fillFake{}, &earlyRegister{}, set, "fr")
	if err := s.EarlyPass(context.Background(), earlySite); err != nil || !strings.Contains(log.String(), "kind=translation_early_full messages=1") {
		t.Errorf("%v, log %s", err, log)
	}
}

// TestTheLanguagesAreThoseReadersAsk (#105 E1): a new process has none, and
// reads nothing for them; the most asked come first, at most
// EarlySettings.Languages; an asking counts half after EarlySettings.Memory
// and is forgotten in the end; with 0 nothing is counted.
func TestTheLanguagesAreThoseReadersAsk(t *testing.T) {
	c, f := &cacheFake{news: []roads.Situation{message("m:1:1", "traffic_kassel", "Laub.")}}, &fillFake{}
	s, _ := earlyService(c, f, &earlyRegister{}, earlySet)
	if err := s.EarlyPass(context.Background(), earlySite); err != nil || f.handOvers != 1 || len(f.langs) != 0 || c.newOf != nil {
		t.Errorf("a new process: %v, languages %v, read %v", err, f.langs, c.newOf)
	}
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return at }
	for n, want := range map[int][]string{0: {}, 1: {"ru"}, 2: {"ru", "en"}, 5: {"ru", "en", "tr"}} {
		r := newReaders(EarlySettings{Languages: n, Memory: 6 * time.Hour}, clock)
		for _, l := range []string{"tr", "ru", "en", "ru"} {
			r.asked(l)
		}
		if got := r.most(); !slices.Equal(got, want) {
			t.Errorf("%d languages: %v, want %v", n, got, want)
		}
	}
	for memory, want := range map[time.Duration][]string{time.Hour: {"en", "ru"}, 24 * time.Hour: {"ru", "en"}} {
		at = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		r := newReaders(EarlySettings{Languages: 5, Memory: memory}, clock)
		for range 3 {
			r.asked("ru")
		}
		at = at.Add(3 * time.Hour)
		r.asked("en")
		if got := r.most(); !slices.Equal(got, want) {
			t.Errorf("memory %s: %v, want %v", memory, got, want)
		}
		at = at.Add(1000 * time.Hour)
		if got := r.most(); len(got) != 0 {
			t.Errorf("memory %s: %v are not forgotten", memory, got)
		}
	}
}

// earlyKeys answers the site's key, or an error, or panics; done is called
// at each reading.
type earlyKeys struct {
	key   *access.Record
	err   error
	panic bool
	done  func()
}

func (k earlyKeys) Lookup(_ context.Context, id string) (access.Record, error) {
	k.done()
	if k.panic {
		panic("a broken key")
	}
	if id != "site" {
		return access.Record{}, access.ErrInvalid
	}
	if k.key != nil {
		return *k.key, k.err
	}
	return earlySite, k.err
}

// TestThePassRunsWhileTheProcessDoes (#105 E1): it runs again and again
// until the context ends, a pass that fails or panics being logged; without
// languages, a fill, a cache or the site's key it does not run.
func TestThePassRunsWhileTheProcessDoes(t *testing.T) {
	for _, k := range []struct {
		name, id, log string
		keys          earlyKeys
		change        func(*Service)
		runs          bool
	}{
		{"on", "site", "", earlyKeys{}, func(*Service) {}, true},
		{"no key read", "site", "kind=translation_early_failed", earlyKeys{err: errors.New("down")}, func(*Service) {}, true},
		{"a panic", "site", "kind=translation_early_failed panic=", earlyKeys{panic: true}, func(*Service) {}, true},
		{"no key named", "", "kind=translation_early_off", earlyKeys{}, func(*Service) {}, false},
		{"no language", "site", "", earlyKeys{}, func(s *Service) { s.set.Early.Languages = 0 }, false},
		{"no fill", "site", "", earlyKeys{}, func(s *Service) { s.repos.TranslationFill = nil }, false},
		{"no cache", "site", "", earlyKeys{}, func(s *Service) { s.repos.Translations = nil }, false},
	} {
		f := &fillFake{}
		s, log := earlyService(&cacheFake{news: []roads.Situation{message("m:1:1", "traffic_kassel", "Laub.")}}, f, &earlyRegister{}, earlySet, "fr")
		k.change(s)
		ctx, cancel := context.WithCancel(context.Background())
		passes := 0
		k.keys.done = func() {
			if passes++; passes == 3 {
				cancel()
			}
		}
		if !k.runs {
			// it returns by itself
			s.KeepEarly(context.Background(), k.keys, k.id)
		} else {
			s.KeepEarly(ctx, k.keys, k.id)
		}
		cancel()
		if (passes >= 3) != k.runs || !strings.Contains(log.String(), k.log) || k.log == "" && log.Len() > 0 {
			t.Errorf("%s: %d passes, log %s", k.name, passes, log)
		}
		if k.name == "on" && f.handOvers < 3 {
			t.Errorf("%d hand-overs in %d passes", f.handOvers, passes)
		}
	}
}
