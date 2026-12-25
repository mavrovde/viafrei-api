package features

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/translationservice"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// serviceFake is a translation service: it tells each text by its words, or
// fails.
type serviceFake struct {
	told   map[string]translation.Told
	err    error
	asked  []translation.Asked
	early  [][]translation.Asked
	landed []string
	calls  int
	spent  []time.Duration
	takes  time.Duration
}

func (f *serviceFake) Translate(_ context.Context, _ string, texts []translation.Asked, spent time.Duration) ([]translation.Told, error) {
	time.Sleep(f.takes)
	f.calls, f.spent = f.calls+1, append(f.spent, spent)
	f.asked = texts
	if f.err != nil {
		return nil, f.err
	}
	out := make([]translation.Told, len(texts))
	for i, t := range texts {
		out[i] = f.told[t.Text]
	}
	return out, nil
}
func (f *serviceFake) Early(_ context.Context, texts []translation.Asked) error {
	f.early = append(f.early, texts)
	return f.err
}
func (f *serviceFake) Mark() uint64 { return 3 }
func (f *serviceFake) Landed(mark uint64, tickets []string) bool {
	if mark != 3 {
		return false
	}
	f.landed = append(f.landed, "asked")
	return tickets == nil || slices.Contains(tickets, "t1")
}

func byService(c *cacheFake, f *serviceFake) *Service {
	s := translating(c, nil)
	s.repos.TranslationFill, s.repos.TranslationService = nil, f
	return s
}

func notes(ctx context.Context) (context.Context, *[]PendingText) {
	var got []PendingText
	return WithPending(ctx, func(t PendingText) { got = append(got, t) }), &got
}

// With the service every text goes to it as plan would clean it, and nothing
// is read of the store; one whose source permits no translation is not sent.
func TestTheServiceIsAskedForWhatMayBeTranslated(t *testing.T) {
	c, f := &cacheFake{}, &serviceFake{told: map[string]translation.Told{
		"Die A1 ist gesperrt.": {Result: &translation.Result{State: translation.Done, Lang: "fr", Text: "L'A1 est fermée."}},
		"Bauarbeiten":          {Result: &translation.Result{State: translation.Pending, Lang: "fr"}, Ticket: "t1"},
		"Kanalbau":             {Result: &translation.Result{State: translation.Pending, Lang: "fr"}},
	}}
	s := byService(c, f)
	at, street := &translation.Point{Lat: 50, Lon: 8}, &geo.Point{Lat: 51, Lon: 9}
	msgs := []translation.Message{
		{Text: "Die A1 ist gesperrt.", Family: "traffic_kassel", Credits: []string{"traffic_kassel"}, Row: translation.Row{Road: "A1"}, At: at},
		{Text: "Die A1 ist gesperrt.", Family: "left_untranslated"},
		{Text: "Bauarbeiten\nTiefbau", Under: "Tiefbau", Family: "traffic_kassel"},
		{Text: "Kanalbau", Family: "traffic_kassel", Beside: true, Streets: true},
		{Text: "null - null", Family: "traffic_kassel"},
		{Text: "Rastatt", Family: "traffic_kassel", Beside: true, Place: true},
		{Text: "null\nTiefbau", Under: "Tiefbau", Family: "traffic_kassel", Beside: true},
		{Text: "Kanal\nTiefbau", Under: "Tiefbau", Family: "traffic_kassel", Beside: true, Streets: true},
	}
	ctx, pending := notes(WithMessageLanguage(context.Background(), "fr"))
	s.streetsAt(ctx, []*geo.Point{nil, nil, street, nil, nil, nil, nil, nil}, msgs)
	out := s.translate(ctx, msgs)
	want := []translation.Asked{
		{Text: "Die A1 ist gesperrt.", Lines: []string{"Die A1 ist gesperrt."}, Kind: translation.KindMessage, Authors: []string{"traffic_kassel", "traffic_kassel"}, Row: translation.Row{Road: "A1"}, At: at},
		{Text: "Bauarbeiten", Lines: []string{"Bauarbeiten"}, Under: "Tiefbau", Kind: translation.KindMessage, Authors: []string{"traffic_kassel"}, At: &translation.Point{Lat: 51, Lon: 9}, AskStreet: true},
		{Text: "Kanalbau", Lines: []string{"Kanalbau"}, Kind: translation.KindWords, Authors: []string{"traffic_kassel"}},
		{Text: "Rastatt", Lines: []string{"Rastatt"}, Kind: translation.KindPlace, Authors: []string{"traffic_kassel"}},
		{Text: "Tiefbau", Lines: []string{"Tiefbau"}, Kind: translation.KindBeside, Authors: []string{"traffic_kassel"}},
		{Text: "Kanal Tiefbau", Lines: []string{"Kanal", "Tiefbau"}, Kind: translation.KindWords, Authors: []string{"traffic_kassel"}},
	}
	if !reflect.DeepEqual(f.asked, want) || c.reads != 0 || len(c.asked) != 0 {
		t.Fatalf("%d reads, asked %+v", c.reads, f.asked)
	}
	if out[0].Text != "L'A1 est fermée." || out[1] != nil || out[2].State != translation.Pending || out[3].State != translation.Pending || out[4] != nil || out[5] != nil {
		t.Errorf("%+v", out)
	}
	if len(*pending) != 2 || (*pending)[0].Tag != "fr t1" || (*pending)[1].Tag != "fr "+translation.Key("Kanalbau") || !(*pending)[0].Landed() || !(*pending)[1].Landed() {
		t.Errorf("pending %+v", *pending)
	}
	if s.translate(WithMessageLanguage(context.Background(), "de"), msgs); f.calls != 1 {
		t.Error("asked for German")
	}
	if len(f.spent) != 1 || f.spent[0] != 0 {
		t.Errorf("spent %v", f.spent)
	}
	if s.translate(ctx, msgs[1:2]); f.calls != 1 {
		t.Error("asked for nothing")
	}
}

// While the service does not answer, what is stored stays translated, the rest
// is pending until it answers again, and nothing is asked or written (#558 D1,
// D3).
func TestWithoutTheServiceTheStoredTranslationsStay(t *testing.T) {
	hit := translation.Key("Die [1] ist gesperrt.")
	c, f := &cacheFake{rows: map[string]string{hit: "La [1] est fermée."}, streets: map[string]string{"1": "Musterstraße"}}, &serviceFake{err: errors.New("down")}
	s := byService(c, f)
	msgs := []translation.Message{{Text: "Die A1 ist gesperrt.", Family: "traffic_kassel"}, {Text: "Hang abgerutscht.", Family: "traffic_kassel"}}
	ctx, pending := notes(WithMessageLanguage(context.Background(), "fr"))
	s.streetsAt(ctx, []*geo.Point{nil, {Lat: 51, Lon: 9}}, msgs)
	out := s.translate(ctx, msgs)
	if out[0].State != translation.Done || out[0].Text != "La A1 est fermée." || out[1].State != translation.Pending || c.reads != 1 || len(c.asked) != 1 || msgs[1].Row.NearStreet != "Musterstraße" {
		t.Errorf("%+v %+v, %d reads, streets %v, %+v", out[0], out[1], c.reads, c.asked, msgs[1])
	}
	if len(*pending) != 1 || !(*pending)[0].Landed() {
		t.Errorf("pending %+v", *pending)
	}
	if s.translate(ctx, msgs); f.calls != 1 {
		t.Error("a later step of the same answer asked again")
	}
	c.err = errors.New("the store is down too")
	if out = s.translate(ctx, msgs); out[0].State != translation.Pending || out[1].State != translation.Pending {
		t.Errorf("%+v", out)
	}
}

// The pass over the new messages hands them to the service whole, though no
// reader asked here yet, and takes them back when they cannot be read. One the
// service did not take is not taken back too.
func TestTheNewMessagesGoToTheService(t *testing.T) {
	c := &cacheFake{news: []roads.Situation{message("m:1:1", "traffic_kassel", "Neue Baustelle."), message("m:1:2", "left_untranslated", "Die A1 ruht."), {ID: "m:1:3", Family: "traffic_kassel"}}}
	f := &serviceFake{err: errors.New("down")}
	s, _ := earlyService(c, &fillFake{}, &earlyRegister{}, earlySet)
	s.repos.TranslationFill, s.repos.TranslationService = nil, f
	s.earlyOnce(context.Background(), earlyKeys{key: &earlySite, done: func() {}}, "site")
	if len(f.early) != 1 || len(f.early[0]) != 1 || f.early[0][0].Text != "Neue Baustelle." || c.reads != 0 {
		t.Fatalf("%+v, %d reads", f.early, c.reads)
	}
	c.newsErr = errors.New("down")
	s.earlyOnce(context.Background(), earlyKeys{key: &earlySite, done: func() {}}, "site")
	if len(f.early) != 2 || f.early[1] == nil || len(f.early[1]) != 0 {
		t.Errorf("%+v", f.early)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.KeepEarly(ctx, earlyKeys{}, "site") // on without a fill; ends with ctx
}

// One answer asks in several steps, one after the other or side by side, and
// waits for a slow service that still answers no longer than one may: each
// step is told what those before waited, and once the time is over the rest is
// told from the store without a call.
func TestTheStepsOfAnAnswerShareOneAllowance(t *testing.T) {
	msgs := []translation.Message{{Text: "Die A1 ist gesperrt.", Family: "traffic_kassel"}}
	f := &serviceFake{takes: 5 * time.Millisecond, told: map[string]translation.Told{"Die A1 ist gesperrt.": {Result: &translation.Result{State: translation.None, Lang: "fr"}}}}
	s := byService(&cacheFake{}, f)
	ctx := WithMessageLanguage(context.Background(), "fr")
	for range 3 {
		s.translate(ctx, msgs)
	}
	if len(f.spent) != 3 || f.spent[0] != 0 || f.spent[1] < 5*time.Millisecond || f.spent[2] < 10*time.Millisecond {
		t.Errorf("told %v", f.spent)
	}
	if s.translate(WithMessageLanguage(context.Background(), "fr"), msgs); f.spent[3] != 0 {
		t.Error("another answer has its own time")
	}

	// the service itself, slow and alive: 4 steps of 60 ms with 100 ms to spend
	var calls atomic.Int64
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		time.Sleep(60 * time.Millisecond)
		_, _ = io.WriteString(w, `{"edition":"e","texts":[{"id":"0","state":"none"}]}`)
	}))
	defer slow.Close()
	c := &cacheFake{rows: map[string]string{translation.Key("Die [1] ist gesperrt."): "La [1] est fermée."}}
	s = byService(c, nil)
	s.repos.TranslationService = translationservice.New(slow.URL, translationservice.Settings{Budget: 100 * time.Millisecond, Timeout: 150 * time.Millisecond, EarlyTimeout: time.Second,
		Failures: 5, Pause: time.Minute, Poll: time.Second, TextsMax: 10, TextMax: 100, TicketsMax: 10, BodyMax: 1 << 10}, nil, time.Now, slog.New(slog.DiscardHandler))
	ctx = WithMessageLanguage(context.Background(), "fr")
	var out []*translation.Result
	for range 4 {
		out = append(out, s.translate(ctx, msgs)...)
	}
	if calls.Load() > 2 || out[0].State != translation.None || out[2].Text != "La A1 est fermée." || out[3].Text != "La A1 est fermée." || c.reads < 2 {
		t.Errorf("%d calls, %d reads, %+v %+v %+v", calls.Load(), c.reads, out[0], out[2], out[3])
	}
}

// Of a text and the one under it, one that says nothing is not sent: the other
// goes alone, whichever of the two it is.
func TestATextGoesAloneWhenTheOtherSaysNothing(t *testing.T) {
	for _, m := range []translation.Message{
		{Text: "Kanalbau\nnull", Under: "null", Family: "traffic_kassel", Beside: true},
		{Text: "null\nKanalbau", Under: "Kanalbau", Family: "traffic_kassel", Beside: true},
	} {
		f := &serviceFake{}
		byService(&cacheFake{}, f).translate(WithMessageLanguage(context.Background(), "fr"), []translation.Message{m})
		if len(f.asked) != 1 || f.asked[0].Text != "Kanalbau" || f.asked[0].Under != "" || !reflect.DeepEqual(f.asked[0].Lines, []string{"Kanalbau"}) {
			t.Errorf("%q: asked %+v", m.Text, f.asked)
		}
	}
}
