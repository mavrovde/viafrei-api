package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// slowlyTranslated answers road questions with one message whose translation
// is pending until stored is set.
type slowlyTranslated struct {
	*fakeFeatures
	stored *atomic.Bool
	reads  *atomic.Int32
	// gate, when set, holds every read until it is closed.
	gate atomic.Pointer[chan struct{}]
}

func (f *slowlyTranslated) answer(ctx context.Context) features.Conditions {
	f.reads.Add(1)
	if g := f.gate.Load(); g != nil {
		<-*g
	}
	r := &translation.Result{State: translation.Pending, Lang: "fr", Terms: []string{}}
	if f.stored.Load() {
		r = &translation.Result{State: translation.Done, Lang: "fr", Text: "glissement de terrain", Machine: true, Terms: []string{}}
	} else {
		features.NotePending(ctx, features.PendingText{Tag: "fr one", Landed: f.stored.Load})
	}
	words, c := "Hang abgerutscht", conditionsAnswer()
	c.Items[1].Description, c.Items[1].Translation = &words, r
	c.Families = slices.Clone(c.Families)
	c.Families[0].Version = "1"
	return c
}

func (f *slowlyTranslated) RoadConditions(ctx context.Context, _ access.Record, _ roads.AreaQuery) (features.Conditions, error) {
	return f.answer(ctx), nil
}

func (f *slowlyTranslated) MotorwayConditions(ctx context.Context, _ access.Record, _ roads.CorridorQuery) (features.Conditions, error) {
	return f.answer(ctx), nil
}

// slowly is a handler over slowlyTranslated and a clock.
func slowly(t *testing.T) (*slowlyTranslated, *clock, http.Handler) {
	t.Helper()
	f := &slowlyTranslated{fakeFeatures: &fakeFeatures{}, stored: &atomic.Bool{}, reads: &atomic.Int32{}}
	clk := &clock{t: fixedNow}
	h, err := httpapi.NewHandler(httpapi.Deps{Config: config.Defaults(), Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: clk.now,
		Auth: &lockedAuth{p: featureScopes()}, Sources: &fakeSources{register: fixtureRegister}, Features: f,
		Versions: &fakeVersions{vs: map[string]string{roadFamily.Source.Family: "1"}, register: "reg-1"}})
	if err != nil {
		t.Fatal(err)
	}
	return f, clk, h
}

// TestOneRequestReadsATranslationIn: while one request reads an answer anew for
// a translation that is there, the others are answered from the copy at once,
// none of them waits.
func TestOneRequestReadsATranslationIn(t *testing.T) {
	for _, target := range []string{"/v1/road-conditions?at=52.52,13.405&lang=fr", "/v1/motorways/A8/conditions?lang=fr"} {
		f, clk, h := slowly(t)
		do(t, h, http.MethodGet, target, bearer)
		f.stored.Store(true)
		clk.add(20 * time.Second)
		gate, told := make(chan struct{}), make(chan string, 1)
		f.gate.Store(&gate)
		go func() { told <- do(t, h, http.MethodGet, target, bearer).Body.String() }()
		for f.reads.Load() < 2 {
			time.Sleep(time.Millisecond)
		}
		copies := make(chan string, 1)
		go func() { copies <- do(t, h, http.MethodGet, target, bearer).Body.String() }()
		select {
		case body := <-copies:
			if !strings.Contains(body, `"state":"pending"`) {
				t.Errorf("%s: %s", target, body)
			}
		case <-time.After(time.Second):
			t.Errorf("%s: a request waits for another's read", target)
		}
		close(gate)
		if body := <-told; !strings.Contains(body, "glissement de terrain") || f.reads.Load() != 2 {
			t.Errorf("%s, %d reads: %s", target, f.reads.Load(), body)
		}
	}
}

// TestAFinishedTranslationIsInTheNextAnswer: an answer that shows a text
// pending is kept while its translation is made and cache.pending_hold long,
// so many texts do not end it one by one, and is then replaced by the next
// request, with no source's version moved: a client that asks with the old
// validator gets the translation, never a 304. A motorway page's answer, held
// as of its read, does the same.
func TestAFinishedTranslationIsInTheNextAnswer(t *testing.T) {
	for _, target := range []string{"/v1/road-conditions?at=52.52,13.405&lang=fr", "/v1/motorways/A8/conditions?lang=fr"} {
		f, clk, h := slowly(t)
		ask := func(inm string) (int, string, string) {
			hd := http.Header{"Authorization": {"Bearer x"}}
			if inm != "" {
				hd.Set("If-None-Match", inm)
			}
			w := do(t, h, http.MethodGet, target, hd)
			return w.Code, w.Header().Get("ETag"), w.Body.String()
		}
		code, etag, body := ask("")
		if code != http.StatusOK || etag == "" || !strings.Contains(body, `"state":"pending"`) {
			t.Fatalf("%s: %d %q %s", target, code, etag, body)
		}
		if code, _, _ := ask(etag); code != http.StatusNotModified || f.reads.Load() != 1 {
			t.Errorf("%s, still pending: %d after %d reads", target, code, f.reads.Load())
		}
		f.stored.Store(true)
		clk.add(19 * time.Second)
		if code, _, _ := ask(etag); code != http.StatusNotModified || f.reads.Load() != 1 {
			t.Errorf("%s, stored just now: %d after %d reads", target, code, f.reads.Load())
		}
		clk.add(time.Second)
		code, now, body := ask(etag)
		if code != http.StatusOK || now == etag || !strings.Contains(body, "glissement de terrain") {
			t.Errorf("%s, stored: %d, the validator changed %t: %s", target, code, now != etag, body)
		}
		if code, _, _ := ask(now); code != http.StatusNotModified || f.reads.Load() != 2 {
			t.Errorf("%s, done: %d after %d reads", target, code, f.reads.Load())
		}
	}
}

// scriptedConditions answers each motorway conditions read as read says.
type scriptedConditions struct {
	*fakeFeatures
	read func(ctx context.Context) (features.Conditions, error)
}

func (f *scriptedConditions) MotorwayConditions(ctx context.Context, _ access.Record, _ roads.CorridorQuery) (features.Conditions, error) {
	return f.read(ctx)
}

// TestAFollowerIsAnsweredFromTheCopyWhenAnotherRequestTookTheRead: a request
// that finds a text of its answer translated since looks whether one is read
// anew already. The one reading fails just then and another takes its place
// before this one does: it follows that one, and is answered from the copy
// at once, not when that read ends. Nothing here waits for time to pass: the
// clock the cache asks between its two looks is where the reads change.
func TestAFollowerIsAnsweredFromTheCopyWhenAnotherRequestTookTheRead(t *testing.T) {
	const target = "/v1/motorways/A8/conditions?lang=fr"
	var (
		h                  http.Handler
		clk                = &clock{t: fixedNow}
		versions           = &fakeVersions{vs: map[string]string{roadFamily.Source.Family: "1"}, register: "reg-1"}
		reads, step        atomic.Int32
		translated, looks  atomic.Bool
		failing, reading   = make(chan struct{}), make(chan struct{})
		firstHere, newHere = make(chan struct{}), make(chan struct{})
		first, second      = make(chan string, 1), make(chan string, 1)
	)
	answer := func(ctx context.Context, state translation.State, version string) features.Conditions {
		r := &translation.Result{State: state, Lang: "fr", Terms: []string{}}
		if state == translation.Done {
			r.Text, r.Machine = "glissement de terrain", true
		} else {
			features.NotePending(ctx, features.PendingText{Tag: "fr one", Landed: func() bool {
				if looks.CompareAndSwap(true, false) {
					step.Store(1) // the request in question: the clock is asked next in its replay
				}
				return translated.Load()
			}})
		}
		words, c := "Hang abgerutscht", conditionsAnswer()
		c.Items[1].Description, c.Items[1].Translation = &words, r
		c.Families = slices.Clone(c.Families)
		c.Families[0].Version = version
		return c
	}
	f := &scriptedConditions{fakeFeatures: &fakeFeatures{}, read: func(ctx context.Context) (features.Conditions, error) {
		switch reads.Add(1) {
		case 1:
			return answer(ctx, translation.Pending, "1"), nil
		case 2:
			close(firstHere)
			<-failing
			return features.Conditions{}, errors.New("down")
		default:
			close(newHere)
			<-reading
			return answer(ctx, translation.Done, "2"), nil
		}
	}}
	now := func() time.Time {
		switch {
		case step.CompareAndSwap(1, 0): // it saw the first read running: that one fails
			close(failing)
			if body := <-first; !strings.Contains(body, "served_stale") {
				t.Errorf("the failed read is not answered stale: %s", body)
			}
			step.Store(2)
		case step.CompareAndSwap(2, 0): // it saw none running: another request reads
			go func() { second <- do(t, h, http.MethodGet, target, bearer).Body.String() }()
			<-newHere
		}
		return clk.now()
	}
	h, waiting, err := httpapi.NewHandlerWatched(httpapi.Deps{Config: config.Defaults(), Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Now: now,
		Auth: &lockedAuth{p: featureScopes()}, Sources: &fakeSources{register: fixtureRegister}, Features: f, Versions: versions})
	if err != nil {
		t.Fatal(err)
	}
	do(t, h, http.MethodGet, target, bearer)
	translated.Store(true)
	versions.change(func(v *fakeVersions) { v.vs[roadFamily.Source.Family] = "2" })
	clk.add(40 * time.Second)
	go func() { first <- do(t, h, http.MethodGet, target, bearer).Body.String() }()
	<-firstHere
	looks.Store(true)
	copied := make(chan string, 1)
	go func() { copied <- do(t, h, http.MethodGet, target, bearer).Body.String() }()
	select {
	case body := <-copied:
		// A request that waited until its own end is given the copy too, but
		// as one served stale.
		if !strings.Contains(body, `"state":"pending"`) || strings.Contains(body, "served_stale") {
			t.Errorf("not the copy at once: %s", body)
		}
	case <-time.After(10 * time.Second):
		t.Error("the request waits for another's read")
	}
	if n := waiting(); n != 1 || reads.Load() != 3 || len(second) != 0 {
		t.Errorf("%d requests follow, %d reads, the read ended: %t", n, reads.Load(), len(second) != 0)
	}
	close(reading)
	if body := <-second; !strings.Contains(body, "glissement de terrain") {
		t.Errorf("the read itself: %s", body)
	}
}
