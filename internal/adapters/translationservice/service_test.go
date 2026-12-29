package translationservice

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/pace"
)

var testSettings = Settings{Budget: 50 * time.Millisecond, Timeout: 100 * time.Millisecond, EarlyTimeout: time.Second, Failures: 3, Pause: time.Minute, Poll: time.Second,
	TextsMax: 100, TextMax: 1000, TicketsMax: 10, BodyMax: 1 << 16}

// stub is the service: it holds every request to the service's own
// description, and answers what the test says, held to it too while ok.
type stub struct {
	t      *testing.T
	d      *description
	mu     sync.Mutex
	status int
	body   string // instead of the answer
	delay  bool
	lands  string
	got    []request
	afters []string
}

func (s *stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.delay {
		s.mu.Unlock()
		<-r.Context().Done()
		s.mu.Lock()
		return
	}
	name, out := "Landings", s.lands
	if r.URL.Path == "/v1/translate" && r.Method == http.MethodPost {
		if err := s.d.check("Request", raw); err != nil {
			s.t.Errorf("the request is not the contract's: %v", err)
		}
		var q request
		_ = json.Unmarshal(raw, &q)
		s.got = append(s.got, q)
		name, out = "Response", answer(q)
	} else {
		if r.URL.Path != "/v1/landings" || r.Method != http.MethodGet {
			s.t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		s.afters = append(s.afters, r.URL.Query().Get("after"))
	}
	if s.body != "" {
		out = s.body
	} else if err := s.d.check(name, []byte(out)); s.status == 0 && err != nil {
		s.t.Errorf("the test's answer is not the contract's: %v", err)
	}
	if s.status != 0 {
		w.WriteHeader(s.status)
	}
	_, _ = io.WriteString(w, out)
}

// answer answers each text by its words.
func answer(q request) string {
	out := []map[string]any{}
	for _, t := range q.Texts {
		one := map[string]any{"id": t.ID, "state": t.Text}
		switch t.Text {
		case "done":
			one["text"], one["machine"], one["terms"] = "Closed.", true, []string{"closed"}
		case "pending":
			one["ticket"], one["leftOut"] = "t1", true
		}
		if q.Purpose != "early" {
			out = append(out, one)
		}
	}
	raw, _ := json.Marshal(map[string]any{"edition": "e1", "texts": out})
	return string(raw)
}

func (s *stub) set(f func(*stub)) { s.mu.Lock(); defer s.mu.Unlock(); f(s) }
func (s *stub) calls() int        { s.mu.Lock(); defer s.mu.Unlock(); return len(s.got) }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

func service(t *testing.T, set Settings) (*Service, *stub, *clock, *bytes.Buffer) {
	t.Helper()
	st := &stub{t: t, d: contract(t), lands: `{"next":"n1","all":false,"landed":[]}`}
	srv := httptest.NewServer(st)
	t.Cleanup(srv.Close)
	clk, log := &clock{t: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}, &bytes.Buffer{}
	return New(srv.URL+"/", set, nil, clk.now, slog.New(slog.NewTextHandler(log, nil))), st, clk, log
}

func asked(texts ...string) []translation.Asked {
	var out []translation.Asked
	for _, t := range texts {
		out = append(out, translation.Asked{Text: t, Kind: translation.KindMessage, Authors: []string{"example_source"}})
	}
	return out
}

// Every field of a text reaches the service by the contract, and each state is
// read as the answers show it.
func TestAnAnswersTextsAreAskedByTheContract(t *testing.T) {
	s, st, _, _ := service(t, testSettings)
	texts := asked("done", "pending", "none", "names")
	texts[0] = translation.Asked{Text: "done", Lines: []string{"done"}, Under: "Tiefbau", Kind: translation.KindWords, Authors: []string{"a", "b"}, At: &translation.Point{Lat: 50, Lon: 8}, AskStreet: true,
		Row: translation.Row{Road: "B7", Place: "Musterstadt", Junction: "Nord", Section: "A – B", Direction: "Süd"}}
	told, err := s.Translate(context.Background(), "en", texts, 0)
	if err != nil || len(told) != 4 {
		t.Fatalf("%v %v", told, err)
	}
	q := st.got[0]
	if one := fmt.Sprintf("%+v %+v", q.Texts[0], *q.Texts[0].Point); q.Lang != "en" || q.Purpose != "answer" || q.BudgetMs != 50 ||
		!strings.Contains(one, "Lines:[done] Under:Tiefbau Kind:words Authors:[a b] Names:{Road:B7 Section:A – B Direction:Süd Place:Musterstadt Junction:Nord}") || !strings.Contains(one, "AskStreet:true} {Lat:50 Lon:8}") {
		t.Errorf("sent %+v %s", q, one)
	}
	if r := told[0]; r.State != translation.Done || r.Text != "Closed." || !r.Machine || r.Lang != "en" || len(r.Terms) != 1 {
		t.Errorf("done %+v", r.Result)
	}
	if r := told[1]; r.State != translation.Pending || r.Ticket != "t1" || !r.LeftOut || r.Text != "" || r.Terms == nil {
		t.Errorf("pending %+v", r)
	}
	if told[2].State != translation.None || told[3].Result != nil {
		t.Errorf("none %+v, names %+v", told[2].Result, told[3].Result)
	}
}

// An answer of more texts than one request may hold sends several; a text
// longer than one may be stays German and is not sent.
func TestTheRequestsKeepToTheServicesLimits(t *testing.T) {
	set := testSettings
	set.TextsMax, set.TextMax = 2, 10
	s, st, _, _ := service(t, set)
	texts := asked("done", "done", strings.Repeat("ü", 11), "none", "done", "done")
	texts[3].Lines = []string{"none"}
	texts[4].Lines = []string{strings.Repeat("ü", 6), strings.Repeat("ü", 5)}
	told, err := s.Translate(context.Background(), "en", texts, 0)
	if err != nil || st.calls() != 2 || told[2].State != translation.None || told[3].State != translation.None || told[4].State != translation.None || told[5].State != translation.Done || told[2].Terms == nil {
		t.Fatalf("%d calls, %+v, %v", st.calls(), told, err)
	}
	if err := s.Early(context.Background(), texts); err != nil {
		t.Fatal(err)
	}
	if q := st.got[2]; q.Purpose != "early" || q.Lang != "" || len(q.Texts) != 2 || q.BudgetMs != 1000 {
		t.Errorf("early %+v", q)
	}
	if err := s.Early(context.Background(), nil); err != nil || st.got[3].Texts == nil {
		t.Errorf("an empty list takes everything back: %v", err)
	}
}

// Whatever the service does, the call ends within its time with a reason, its
// log line quotes no text, and after Failures in a row none is made: the
// answers cost it nothing until one asks again, whose failure alone starts the
// pause anew (#558 D1, D4, D5, D6).
func TestAServiceThatDoesNotAnswerIsLeftAloneForAWhile(t *testing.T) {
	for name, k := range map[string]struct {
		fault  func(*stub)
		reason string
	}{
		"slow":           {func(s *stub) { s.delay = true }, "timeout"},
		"500":            {func(s *stub) { s.status = 500 }, "status"},
		"busy":           {func(s *stub) { s.status = 503 }, "busy"},
		"400":            {func(s *stub) { s.status = 400 }, "status"},
		"moved":          {func(s *stub) { s.status = 302 }, "status"},
		"nonsense":       {func(s *stub) { s.body = "<html>" }, "malformed"},
		"no texts":       {func(s *stub) { s.body = `{"edition":"e","texts":[]}` }, "malformed"},
		"another id":     {func(s *stub) { s.body = `{"edition":"e","texts":[{"id":"7","state":"none"}]}` }, "malformed"},
		"another state":  {func(s *stub) { s.body = `{"edition":"e","texts":[{"id":"0","state":"well"}]}` }, "malformed"},
		"done, no words": {func(s *stub) { s.body = `{"edition":"e","texts":[{"id":"0","state":"done","text":" "}]}` }, "malformed"},
		"endless": {func(s *stub) {
			s.body = `{"edition":"` + strings.Repeat("e", 1<<16) + `","texts":[{"id":"0","state":"none"}]}`
		}, "malformed"},
	} {
		t.Run(name, func(t *testing.T) {
			s, st, clk, log := service(t, testSettings)
			s.Poll(context.Background())
			mark := s.Mark()
			st.set(k.fault)
			var waited []time.Duration
			for range pace.Measures {
				began := time.Now()
				if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), k.reason) {
					t.Fatalf("%v", err)
				}
				waited = append(waited, time.Since(began))
			}
			if d := pace.Median(waited); d > time.Second {
				t.Errorf("waited %s", d)
			}
			before := st.calls()
			if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), "paused") || st.calls() != before {
				t.Errorf("asked while it is left alone: %v", err)
			}
			if s.Poll(context.Background()); s.Landed(mark, nil) {
				t.Error("an answer kept is told anew while the service is away")
			}
			clk.add(time.Minute)
			if !s.Landed(mark, nil) {
				t.Error("the pause is over: a kept answer may ask")
			}
			if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), k.reason) {
				t.Errorf("the one that asks: %v", err)
			}
			if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), "paused") || s.Landed(mark, nil) {
				t.Errorf("one failure starts the pause again: %v", err)
			}
			st.set(func(s *stub) { s.delay, s.status, s.body = false, 0, "" })
			clk.add(time.Minute)
			if told, err := s.Translate(context.Background(), "en", asked("done"), 0); err != nil || told[0].State != translation.Done {
				t.Errorf("back: %v", err)
			}
			s.Poll(context.Background())
			if n, up := s.Counts(); !up || !s.Landed(mark, nil) || n.Reasons[k.reason] != 4 || n.Paused != 2 || n.Down != 2*time.Minute {
				t.Errorf("up %v, %+v", up, n)
			}
			s.logStats()
			for _, want := range []string{"kind=translation_service_failed reason=" + k.reason, "kind=translation_service_down reason=" + k.reason, "kind=translation_service_up", "kind=translation_service_stats up=true", "down_seconds="} {
				if !strings.Contains(log.String(), want) {
					t.Errorf("no %q in %s", want, log)
				}
			}
			if strings.Contains(log.String(), "done") || strings.Contains(log.String(), "http://") {
				t.Errorf("the log says too much: %s", log)
			}
		})
	}
}

// A service that is not there is no matter of the start, and one failure says
// no more than one.
func TestAServiceThatIsNotThere(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	for _, base := range []string{gone.URL, "http://bad host"} {
		var log bytes.Buffer
		s := New(base, testSettings, nil, time.Now, slog.New(slog.NewTextHandler(&log, nil)))
		if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), "unreachable") {
			t.Errorf("%v", err)
		}
		s.Poll(context.Background())
		s.Poll(context.Background())
		if strings.Count(log.String(), "translation_landings_failed") != 1 || s.Landed(0, nil) {
			t.Errorf("%s", &log)
		}
	}
}

// A caller that went away says nothing about the service.
func TestACallerThatWentAwayIsNoFailureOfTheService(t *testing.T) {
	s, st, _, log := service(t, testSettings)
	st.set(func(s *stub) { s.delay = true })
	for range 5 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		if _, err := s.Translate(ctx, "en", asked("done"), 0); err == nil {
			t.Error("answered")
		}
		cancel()
	}
	if n, up := s.Counts(); !up || n.Failed != 0 || n.Asked != 5 || log.Len() != 0 {
		t.Errorf("up %v %+v %s", up, n, log)
	}
}

// A ticket lands for the answers from before, once; a service that started
// again, and a memory that is full, land them all.
func TestTicketsLand(t *testing.T) {
	s, st, _, _ := service(t, testSettings)
	poll := func(lands string) {
		st.set(func(s *stub) { s.lands = lands })
		s.Poll(context.Background())
	}
	poll(`{"next":"n1","all":true,"landed":[]}`)
	mark := s.Mark()
	poll(`{"next":"n 2","all":false,"landed":["t1"]}`)
	if !s.Landed(mark, []string{"t0", "t1"}) || s.Landed(mark, []string{"t2"}) || s.Landed(s.Mark(), []string{"t1"}) {
		t.Error("a ticket")
	}
	poll(`{"next":"n3","all":true,"landed":[]}`)
	if !s.Landed(mark, []string{"t2"}) || s.Landed(s.Mark(), []string{"t2"}) {
		t.Error("all")
	}
	mark = s.Mark()
	poll(`{"next":"n4","all":false,"landed":["1","2","3","4","5","6"]}`)
	if s.Landed(mark, []string{"t2"}) {
		t.Error("before the memory is full")
	}
	poll(`{"next":"n5","all":false,"landed":["7","8","9","10","11"]}`)
	if !s.Landed(mark, []string{"t2"}) || len(s.landed) != 0 {
		t.Error("a full memory")
	}
	mark = s.Mark()
	st.set(func(s *stub) { s.body = "{}" })
	if s.Poll(context.Background()); s.Mark() != mark {
		t.Error("nonsense landed")
	}
	if got := strings.Join(st.afters, ","); got != ",n1,n 2,n3,n4,n5" {
		t.Errorf("asked after %s", got)
	}
}

// lines tells of each line of a log: a send waits for its reader until the test ends.
type lines struct {
	ctx context.Context
	c   chan string
}

func (l lines) Write(p []byte) (int, error) {
	select {
	case l.c <- string(p):
	case <-l.ctx.Done():
	}
	return len(p), nil
}

// Keep asks and logs its counts on its own, and ends with its context.
func TestKeepAsksUntilItEnds(t *testing.T) {
	set := testSettings
	set.Poll, set.StatsEvery = time.Millisecond, time.Millisecond
	s, _, _, _ := service(t, set)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	log := lines{ctx, make(chan string)}
	s.log = slog.New(slog.NewTextHandler(log, nil))
	done := make(chan struct{})
	go func() { s.Keep(ctx); close(done) }()
	for asked, counted := false, false; !asked || !counted; asked = s.Mark() > 0 {
		select {
		case line := <-log.c:
			counted = counted || strings.Contains(line, "kind=translation_service_stats")
		case <-ctx.Done():
			t.Fatalf("asked %v, counted %v", asked, counted)
		}
	}
	cancel()
	<-done
}

// A service that names its landings and translates nothing is as far away as
// one that is not there: while it is left alone nothing is asked of it, and no
// kept answer is told anew for it.
func TestAServiceLeftAloneIsNotAskedForLandings(t *testing.T) {
	var lands, translations int
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			lands++
			_, _ = io.WriteString(w, `{"next":"n","all":false,"landed":[]}`)
			return
		}
		translations++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer broken.Close()
	s := New(broken.URL, testSettings, nil, time.Now, slog.New(slog.DiscardHandler))
	mark := s.Mark()
	for i := range 3 {
		if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil {
			t.Fatal("answered")
		}
		s.Poll(context.Background())
		if s.Landed(mark, nil) != (i < 2) {
			t.Errorf("after %d failures: told anew %v", i+1, i >= 2)
		}
	}
	if lands != 2 || translations != 3 {
		t.Errorf("%d askings for landings, %d for translations", lands, translations)
	}
}

// The texts go nowhere but to the service.
func TestARedirectIsNotFollowed(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the texts went elsewhere") }))
	defer elsewhere.Close()
	srv := httptest.NewServer(http.RedirectHandler(elsewhere.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	s := New(srv.URL, testSettings, nil, time.Now, slog.New(slog.DiscardHandler))
	if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), "status 307") {
		t.Errorf("%v", err)
	}
}

// A service that answers requests of no reader's text (the new messages, the
// landings, a text too long to send) and fails the readers' stays paused.
func TestOnlyAReadersTextsSayThatTheServiceIsBack(t *testing.T) {
	set := testSettings
	set.TextMax = 10
	s, st, clk, _ := service(t, set)
	st.set(func(s *stub) { s.status = 500 })
	fail := func(reason string) {
		t.Helper()
		if _, err := s.Translate(context.Background(), "en", asked("done"), 0); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%v, want %s", err, reason)
		}
	}
	for range 3 {
		fail("status")
	}
	for range 3 {
		clk.add(time.Minute)
		before := st.calls()
		s.Poll(context.Background())
		if err := s.Early(context.Background(), asked("done")); err == nil {
			t.Error("the new messages are sent")
		}
		if told, err := s.Translate(context.Background(), "en", asked("eleven chars"), 0); err != nil || told[0].State != translation.None {
			t.Errorf("a text too long: %v", err)
		}
		if _, up := s.Counts(); up || st.calls() != before || len(st.afters) != 0 {
			t.Errorf("up %v after %d calls", up, st.calls()-before)
		}
		fail("status")
		fail("paused")
	}
	// while the readers are answered, the new messages say nothing
	s, st, _, _ = service(t, set)
	st.set(func(s *stub) { s.status = 500 })
	for range 5 {
		_ = s.Early(context.Background(), asked("done"))
	}
	if n, up := s.Counts(); !up || n.Failed != 5 {
		t.Errorf("up %v %+v", up, n)
	}
}

// What an answer waited before is taken off its time and off what the service
// is told; with nothing left it is not asked. Such a call that takes too long
// is no failure of the service.
func TestAnAnswersLaterStepHasLessTime(t *testing.T) {
	s, st, _, _ := service(t, testSettings)
	if _, err := s.Translate(context.Background(), "en", asked("done"), 20*time.Millisecond); err != nil || st.got[0].BudgetMs != 30 {
		t.Errorf("%v %+v", err, st.got)
	}
	if _, err := s.Translate(context.Background(), "en", asked("done"), 50*time.Millisecond); err == nil || !strings.Contains(err.Error(), "spent") || st.calls() != 1 {
		t.Errorf("%v, %d calls", err, st.calls())
	}
	st.set(func(s *stub) { s.delay = true })
	for range 4 {
		if _, err := s.Translate(context.Background(), "en", asked("done"), 49*time.Millisecond); err == nil || !strings.Contains(err.Error(), "timeout") {
			t.Errorf("%v", err)
		}
	}
	if _, up := s.Counts(); !up {
		t.Error("paused for the time the answer had spent")
	}
}
