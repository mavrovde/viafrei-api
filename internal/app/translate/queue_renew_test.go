package translate_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestWhatIsShownHeldIsRenewedLast: a sentence shown in a translation held
// from before is asked after every one a reader waits for and after those no
// answer has shown, the most shown first; once a reader waits for it, it is
// his; one cooling, one of no language served or with more placeholders than a
// translation can carry is not kept, nor are more than the most.
func TestWhatIsShownHeldIsRenewedLast(t *testing.T) {
	hold := make(chan struct{})
	s := &stub{answer: func(model, text string) translation.Outcome {
		if text == "Erstens" {
			<-hold
		}
		if text == "Fehler" {
			return translation.Outcome{Reason: translation.Unavailable}
		}
		return echo(model, text)
	}}
	set := settings
	set.CoolingMax, set.EarlyCalls = 3, 5
	q, _, log := queue(t, newCache(), s, set)
	ctx, asked := context.Background(), func() []string {
		var out []string
		for _, a := range s.asked() {
			_, text, _ := strings.Cut(a, ":")
			out = append(out, text)
		}
		return out
	}
	// one is in flight while the others are handed over
	q.Enqueue(job("en", "Erstens"))
	q.Renew(job("en", "Erstens"))
	many := job("en", "Viele")
	many.Slots = translation.MaxSlots + 1
	q.Renew(many)
	for _, text := range []string{"Rar", "Oft", "Gefragt", "Zu viel", "Oft"} {
		q.Renew(job("en", text))
	}
	q.Renew(job("xx", "Oft"))
	q.Early([]string{"en"}, []translation.Job{job("en", "Neu")})
	q.Enqueue(job("en", "Gefragt"))
	close(hold)
	q.Drain(ctx)
	if got, want := asked(), []string{"Erstens", "Gefragt", "Neu", "Oft", "Rar"}; !slices.Equal(got, want) {
		t.Errorf("asked %q, want %q", got, want)
	}
	if n := q.Counts(); n.Shown != 2 || n.Queued != 4 || n.Stored != 4 || n.EarlyStored != 1 || n.Skipped != 0 {
		t.Errorf("counts %+v", n)
	}
	q.LogStats()
	if !strings.Contains(log.String(), "renew_now=0") {
		t.Error("what waits to be renewed is not logged")
	}
	// one the translator failed on cools and is not asked again
	q.Renew(job("en", "Fehler"))
	q.Drain(ctx)
	n := len(asked())
	if !slices.Contains(asked(), "Fehler") {
		t.Error("not renewed by a queue with nothing else to do")
	}
	q.Renew(job("en", "Fehler"))
	q.Drain(ctx)
	if len(asked()) != n {
		t.Errorf("asked again while cooling: %q", asked())
	}
}

// TestOfThoseShownAsOftenTheLoadedModelsComeFirst: the translator holds two
// models, so of the sentences shown as often those of the model it used last
// are renewed first, each language's by their keys.
func TestOfThoseShownAsOftenTheLoadedModelsComeFirst(t *testing.T) {
	hold := make(chan struct{})
	s := &stub{answer: func(model, text string) translation.Outcome {
		if text == "Erstens" {
			<-hold
		}
		return echo(model, text)
	}}
	set := settings
	set.CoolingMax = 20
	q, _, _ := queue(t, newCache(), s, set)
	q.Enqueue(job("fr", "Erstens"))
	var want []string
	for _, lang := range []string{"fr", "en"} {
		texts := []string{"Eins", "Zwei", "Drei", "Vier", "Fünf", "Sechs", "Sieben", "Acht"}
		slices.SortFunc(texts, func(a, b string) int { return strings.Compare(translation.Key(a), translation.Key(b)) })
		for _, text := range texts {
			want = append(want, "opus-mt-de-"+lang+":"+text)
		}
	}
	for _, text := range []string{"Eins", "Zwei", "Drei", "Vier", "Fünf", "Sechs", "Sieben", "Acht"} {
		q.Renew(job("en", text))
		q.Renew(job("fr", text))
	}
	close(hold)
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got[1:], want) {
		t.Errorf("asked %q, want %q", got[1:], want)
	}
}

// TestASentenceInFlightForNobodyIsNotRenewedToo: an answer that shows it
// meanwhile, held from before, does not have it done twice.
func TestASentenceInFlightForNobodyIsNotRenewedToo(t *testing.T) {
	begun, hold := make(chan struct{}), make(chan struct{})
	s := &stub{answer: func(model, text string) translation.Outcome {
		close(begun)
		<-hold
		return echo(model, text)
	}}
	set := settings
	set.EarlyCalls = 5
	q, _, _ := queue(t, newCache(), s, set)
	q.Early([]string{"en"}, []translation.Job{job("en", "Neu")})
	<-begun
	q.Renew(job("en", "Neu"))
	close(hold)
	q.Drain(context.Background())
	if n := q.Counts(); n.EarlyStored != 1 || n.Queued != 0 {
		t.Errorf("counts %+v", n)
	}
}
