package features

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TranslationService is the translation service in a process of its own
// (translation.service_url). With it this process stores no translation and
// asks no model.
type TranslationService interface {
	// Translate answers the texts in lang, in their order. An answer that
	// waited spent for it before waits only for what is left of the time one
	// answer has; an error says that the service did not answer in it, and it
	// has logged why.
	Translate(ctx context.Context, lang string, texts []translation.Asked, spent time.Duration) ([]translation.Told, error)
	// Early hands over the new messages an answer would show, in the place of
	// those before.
	Early(ctx context.Context, texts []translation.Asked) error
	// Mark is the moment an answer is asked at; Landed whether one of tickets
	// has more of its text translated since, or, with none, whether the
	// service answered since.
	Mark() uint64
	Landed(mark uint64, tickets []string) bool
}

type serviceTimeKey struct{}

// serviceTime is how long one answer waited for the translation service, over
// all the steps its texts are asked in, and whether a step went without it.
type serviceTime struct {
	mu     sync.Mutex
	spent  time.Duration
	failed bool
}

// ask is one step's asking. After one that failed no other of the answer asks:
// its texts are told from the store at once.
func (t *serviceTime) ask(call func(spent time.Duration) error) bool {
	t.mu.Lock()
	spent, failed := t.spent, t.failed
	t.mu.Unlock()
	if failed {
		return false
	}
	began := time.Now()
	err := call(spent)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.spent += time.Since(began)
	t.failed = t.failed || err != nil
	return err == nil
}

// serviceText is the message as the service is asked for it, cleaned as plan
// cleans it; false when it is not translated (plannable).
func (s *Service) serviceText(m translation.Message) (translation.Asked, bool) {
	note := s.plannable(m)
	if note == nil {
		return translation.Asked{}, false
	}
	out := translation.Asked{Text: *note, Lines: roads.NoteLines(cmp.Or(m.Lines, m.Text), *note), Kind: translation.KindOf(m), Row: m.Row, At: m.At,
		Authors: append([]string{m.Family}, m.Credits...)}
	if m.Street != nil {
		out.At, out.AskStreet = m.Street, true
	}
	if over, cut := strings.CutSuffix(m.Text, "\n"+m.Under); cut && m.Under != "" && (out.Kind == translation.KindMessage || out.Kind == translation.KindBeside) {
		// two texts, each through the entry rule by itself, as plan reads them
		top, under := roads.NoteOf(&over), roads.NoteOf(&m.Under)
		switch {
		case top != nil && under != nil:
			out.Text, out.Lines, out.Under = *top, roads.NoteLines(over, *top), *under
		case top != nil:
			out.Text, out.Lines = *top, roads.NoteLines(over, *top)
		case under != nil:
			out.Text, out.Lines = *under, roads.NoteLines(m.Under, *under)
		}
	}
	return out, true
}

// translateByService answers the messages by the translation service. A text
// shown pending is told anew once its ticket lands, one the service did not
// reach once it answers again. The steps of one answer wait for it no longer
// together than one may (serviceTime). While it does not answer, every message is
// answered from the stored translations as they are read here, and nothing is
// written or asked: what was translated stays so, the rest is pending.
func (s *Service) translateByService(ctx context.Context, lang string, msgs []translation.Message) []*translation.Result {
	service := s.repos.TranslationService
	out := make([]*translation.Result, len(msgs))
	var asked []translation.Asked
	var at []int
	for i, m := range msgs {
		if t, ok := s.serviceText(m); ok {
			asked, at = append(asked, t), append(at, i)
		}
	}
	if len(asked) == 0 {
		return out
	}
	mark := service.Mark()
	var told []translation.Told
	waited, _ := ctx.Value(serviceTimeKey{}).(*serviceTime) // set with the language
	if !waited.ask(func(spent time.Duration) (err error) {
		told, err = service.Translate(ctx, lang, asked, spent)
		return err
	}) {
		s.readStreets(ctx, streetsOf(msgs), msgs)
		return s.translateHere(ctx, msgs, storedOnly{service, mark})
	}
	var tickets, unread []string
	for k, t := range told {
		out[at[k]] = t.Result
		switch {
		case t.Result == nil || t.State != translation.Pending:
		case t.Ticket != "":
			tickets = append(tickets, t.Ticket)
		default:
			unread = append(unread, translation.Key(asked[k].Text))
		}
	}
	for _, waiting := range []struct{ names, tickets []string }{{tickets, tickets}, {unread, nil}} {
		if len(waiting.names) > 0 {
			names := slices.Compact(slices.Sorted(slices.Values(waiting.names)))
			NotePending(ctx, PendingText{Tag: lang + " " + strings.Join(names, " "), Landed: func() bool { return service.Landed(mark, waiting.tickets) }})
		}
	}
	return out
}

// streetsOf are the points the messages ask a street of.
func streetsOf(msgs []translation.Message) []*geo.Point {
	out := make([]*geo.Point, len(msgs))
	for i, m := range msgs {
		out[i] = (*geo.Point)(m.Street)
	}
	return out
}

// earlyByService hands the service the new messages; it knows the languages
// its readers ask. One it did not take is logged by the client, and the next
// pass takes its place.
func (s *Service) earlyByService(ctx context.Context, msgs []translation.Message) {
	texts := []translation.Asked{}
	for _, m := range msgs {
		if t, ok := s.serviceText(m); ok {
			texts = append(texts, t)
		}
	}
	_ = s.repos.TranslationService.Early(ctx, texts)
}

// storedOnly is the fill of answers read while the translation service does
// not answer: nothing is asked and nothing written, and an answer that shows a
// text pending is told anew once the service answers again.
type storedOnly struct {
	service TranslationService
	mark    uint64
}

func (storedOnly) Early([]string, []translation.Job) {
	// Nothing to do: the service alone translates.
}
func (storedOnly) Enqueue(translation.Job) translate.Result { return translate.Full }
func (storedOnly) Renew(translation.Job) {
	// Nothing to do: the service alone translates.
}
func (storedOnly) Touch(string, string, []string) {
	// Nothing to do: the service alone writes.
}
func (f storedOnly) Mark() uint64 { return f.mark }
func (f storedOnly) Landed(mark uint64, _ string, _ []string) bool {
	return f.service.Landed(mark, nil)
}
