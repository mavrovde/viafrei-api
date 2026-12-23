package translate_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestTheFillAsksAgainWithFewerPlaceholders (#105 E1): a sentence no form
// carried is asked again whole with what belongs together as one
// placeholder, then clause by clause, within Settings.PartCalls; it is
// stored only when every placeholder came back once, and with
// Settings.PartSlots 0 it is refused as before.
func TestTheFillAsksAgainWithFewerPlaceholders(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	said := func(text string) translation.Outcome { return translation.Outcome{Model: en, Text: text} }
	const (
		dated   = "Die [1] wird vom [2] bis [3] gesperrt."
		clauses = "Die [1] an [2] ruht; Ende der [3]"
	)
	n, d := translation.SlotName, translation.SlotDateTime
	for _, k := range []struct {
		name, text  string
		kinds       []translation.SlotKind
		slots, most int
		script      []translation.Outcome
		asked       []string
		row, log    string
		counts      translate.Counts
	}{
		{"off", dated, []translation.SlotKind{n, d, d}, 0, 12,
			[]translation.Outcome{broken, broken, broken, said("The [1] will be closed [2].")}, nil, "", "why=placeholders placeholders=3 together=2",
			translate.Counts{Refused: 1, FormCalls: 2}},
		{"a span as one", dated, []translation.SlotKind{n, d, d}, 2, 12,
			[]translation.Outcome{broken, broken, broken, said(" The [1] will be closed [2]. ")},
			[]string{"Die [1] wird [2] gesperrt."}, "The [1] will be closed from [2] to [3].", "way=together",
			translate.Counts{Stored: 1, RescuedTogether: 1, FormCalls: 2, PartCalls: 1}},
		{"a span as one, in another form", dated, []translation.SlotKind{n, d, d}, 2, 12,
			[]translation.Outcome{broken, broken, broken, broken, said("The {1} will be closed {2}.")},
			[]string{"Die [1] wird [2] gesperrt.", "Die {1} wird {2} gesperrt."}, "The [1] will be closed from [2] to [3].", "way=together",
			translate.Counts{Stored: 1, RescuedTogether: 1, FormCalls: 2, PartCalls: 2}},
		{"nowhere to cut", dated, []translation.SlotKind{n, d, d}, 2, 12,
			[]translation.Outcome{broken, broken, broken, broken, broken, broken},
			[]string{"Die [1] wird [2] gesperrt.", "Die {1} wird {2} gesperrt.", "Die X1 wird X2 gesperrt."}, "", "why=placeholders",
			translate.Counts{Refused: 1, FormCalls: 2, PartCalls: 3}},
		{"clause by clause", clauses, []translation.SlotKind{n, n, n}, 2, 12,
			[]translation.Outcome{broken, broken, broken, said("The [1] at [2] rests."), said("End of the [1].")},
			[]string{"Die [1] an [2] ruht", "Ende der [1]"}, "The [1] at [2] rests; End of the [3]", "kind=translation_rescued key=" + translation.Key(clauses) + " lang=en model=" + en + " way=clauses",
			translate.Counts{Stored: 1, RescuedParts: 1, FormCalls: 2, PartCalls: 2}},
		{"one clause stays broken", clauses, []translation.SlotKind{n, n, n}, 2, 12,
			[]translation.Outcome{broken, broken, broken, said("The [1] at [2] rests."), broken, broken, broken},
			[]string{"Die [1] an [2] ruht", "Ende der [1]", "Ende der {1}", "Ende der X1"}, "", "why=placeholders",
			translate.Counts{Refused: 1, FormCalls: 2, PartCalls: 4}},
		{"an answer without a word is none", clauses, []translation.SlotKind{n, n, n}, 2, 12,
			[]translation.Outcome{broken, broken, broken, said("The [1] at [2] rests."), said("[1]."), said("{1}"), said("X1 -")},
			[]string{"Die [1] an [2] ruht", "Ende der [1]", "Ende der {1}", "Ende der X1"}, "", "why=placeholders",
			translate.Counts{Refused: 1, FormCalls: 2, PartCalls: 4}},
		{"the calls run out", clauses, []translation.SlotKind{n, n, n}, 2, 1,
			[]translation.Outcome{broken, broken, broken, said("The [1] at [2] rests."), said("End of the [1].")},
			[]string{"Die [1] an [2] ruht"}, "", "why=placeholders",
			translate.Counts{Refused: 1, FormCalls: 2, PartCalls: 1}},
		{"a clause without a word is not asked", "Die [1] an der [2]: [3]", []translation.SlotKind{n, n, n}, 2, 12,
			[]translation.Outcome{broken, broken, broken, said("The [1] at [2] rests")},
			[]string{"Die [1] an der [2]"}, "The [1] at [2] rests: [3]", "way=clauses",
			translate.Counts{Stored: 1, RescuedParts: 1, FormCalls: 2, PartCalls: 1}},
		{"no answer is no refusal", dated, []translation.SlotKind{n, d, d}, 2, 12,
			[]translation.Outcome{broken, broken, broken, {Reason: translation.Busy}},
			[]string{"Die [1] wird [2] gesperrt."}, "", "reason=busy",
			translate.Counts{Failed: 1, FormCalls: 2, PartCalls: 1}},
		{"another model ends it", dated, []translation.SlotKind{n, d, d}, 2, 12,
			[]translation.Outcome{broken, broken, broken, {Model: "opus-mt-de-en@000000000000", Text: "The [1] will be closed [2]."}},
			[]string{"Die [1] wird [2] gesperrt."}, "", "why=model",
			translate.Counts{Refused: 1, FormCalls: 2, PartCalls: 1}},
	} {
		c, s := newCache(), &stub{script: k.script}
		set := settings
		set.PartSlots, set.PartCalls = k.slots, k.most
		q, _, log := queue(t, c, s, set)
		j := job("en", k.text)
		j.Slots, j.Kinds = len(k.kinds), k.kinds
		q.Enqueue(j)
		q.Drain(context.Background())
		var asked []string
		for _, a := range s.asked()[3:] {
			asked = append(asked, strings.TrimPrefix(a, "opus-mt-de-en:"))
		}
		if !slices.Equal(asked, k.asked) {
			t.Errorf("%s: asked %q, want %q", k.name, asked, k.asked)
		}
		if got := c.rows[row{j.Key, "en", model("en")}]; got != k.row {
			t.Errorf("%s: row %q, want %q", k.name, got, k.row)
		}
		k.counts.Shown, k.counts.Queued = 1, 1
		if got := q.Counts(); got != k.counts {
			t.Errorf("%s: counts %+v, want %+v", k.name, got, k.counts)
		}
		if !strings.Contains(log.String(), k.log) || strings.Contains(log.String(), "gesperrt") {
			t.Errorf("%s: log %s, want %q", k.name, log, k.log)
		}
	}
}

// TestAPivotThatLostAPlaceholderIsNotMended (#105 E1): an English row that
// does not carry every placeholder of the German is never stored in another
// language, however well its own ones come back.
func TestAPivotThatLostAPlaceholderIsNotMended(t *testing.T) {
	c := newCache()
	s := &stub{answer: func(m, text string) translation.Outcome {
		return translation.Outcome{Model: translation.ModelVersion(m), Text: text}
	}}
	set := settings
	set.PartSlots, set.PartCalls = 2, 12
	q, _, _ := queue(t, c, s, set)
	j := job("ru", "Die [1] an [2] ruht; Ende [3]")
	j.Slots = 3
	c.rows[row{j.Key, "en", model("en")}] = "The [1] rests; End [3]"
	q.Enqueue(j)
	q.Drain(context.Background())
	if got := q.Counts(); got.Stored != 0 || got.Refused != 1 || len(c.rows) != 1 {
		t.Errorf("counts %+v, rows %v", got, c.rows)
	}
}

// TestTheStatsLineCountsTheParts (#105 E1): the window's line names the
// sentences carried with fewer placeholders and the calls made for them.
func TestTheStatsLineCountsTheParts(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	s := &stub{script: []translation.Outcome{
		broken, broken, broken, {Model: en, Text: "[1] rests"},
		broken, broken, broken, {Model: en, Text: "The [1] at [2] rests"}, {Model: en, Text: "End [1]"},
	}}
	set := settings
	set.StatsEvery, set.PartSlots, set.PartCalls = time.Hour, 2, 12
	q, _, log := queue(t, newCache(), s, set)
	for _, text := range []string{"[1] [2] [3] ruht", "Die [1] an [2] ruht; Ende [3]"} {
		j := job("en", text)
		j.Slots = 3
		q.Enqueue(j)
		q.Drain(context.Background())
	}
	q.LogStats()
	q.LogStats()
	for _, w := range []string{"rescued_together=1 rescued_parts=1 part_calls=3", "rescued_together=0 rescued_parts=0 part_calls=0"} {
		if !strings.Contains(log.String(), w) {
			t.Errorf("no %s in %s", w, log)
		}
	}
}

// TestASentenceOfManyCallsLetsGoOfItsRow (#105 E1): no call begins once the
// row's lock is held for Settings.AskTime; the asking goes on under a new
// lock with the answers it has, none asked for twice.
func TestASentenceOfManyCallsLetsGoOfItsRow(t *testing.T) {
	const text = "Die [1] an [2] ruht; Ende der [3]"
	for _, k := range []struct {
		askTime time.Duration
		locks   []int
		stored  int
	}{
		{5 * time.Second, []int{3, 2}, 1},
		{2 * time.Second, []int{2, 2, 1}, 1},
		// one call each time, and Settings.WaitAsks are 3
		{time.Second, []int{1, 1, 1}, 0},
	} {
		c := &locks{cache: newCache()}
		s := &stub{}
		set := settings
		set.PartSlots, set.PartCalls, set.AskTime = 2, 12, k.askTime
		clk := &clock{t: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
		s.answer = func(m, text string) translation.Outcome {
			clk.add(1800 * time.Millisecond)
			c.calls[len(c.calls)-1]++
			answer := "closed."
			switch text {
			case "Die [1] an [2] ruht":
				answer = "The [1] at [2] rests."
			case "Ende der [1]":
				answer = "End of the [1]."
			}
			return translation.Outcome{Model: translation.ModelVersion(m), Text: answer}
		}
		var log bytes.Buffer
		q := translate.New(context.Background(), c, s, set, clk.now, slog.New(slog.NewTextHandler(&log, nil))).WithSleep(func(context.Context, time.Duration) {})
		j := job("en", text)
		j.Slots = 3
		q.Enqueue(j)
		q.Drain(context.Background())
		if !slices.Equal(c.calls, k.locks) {
			t.Errorf("%s: calls under each lock %v, want %v", k.askTime, c.calls, k.locks)
		}
		if got := q.Counts(); got.Stored != k.stored || got.Failed != 1-k.stored || got.Refused != 0 {
			t.Errorf("%s: counts %+v, log %s", k.askTime, got, &log)
		}
	}
}

// locks is a cache that counts the calls made under each lock of a row.
type locks struct {
	*cache
	calls []int
}

func (l *locks) Locked(ctx context.Context, key, lang, model string, fill func(string, bool) (string, bool)) (bool, error) {
	l.calls = append(l.calls, 0)
	return l.cache.Locked(ctx, key, lang, model, fill)
}

// TestASlowPartNeverStartsTheSentenceAnew (#105 E1): a part the translator
// has taken or reads its model in for is asked again alone, the answers
// before it kept, and every such call counts to Settings.PartCalls.
func TestASlowPartNeverStartsTheSentenceAnew(t *testing.T) {
	en := translation.ModelVersion("opus-mt-de-en")
	broken := translation.Outcome{Model: en, Text: "closed."}
	const text = "Die [1] an [2] ruht; Ende der [3]"
	first := translation.Outcome{Model: en, Text: "The [1] at [2] rests."}
	taken, loading := translation.Outcome{Reason: translation.Taken}, translation.Outcome{Reason: translation.Loading}
	last := translation.Outcome{Model: en, Text: "End of the [1]."}
	for _, k := range []struct {
		name   string
		most   int
		calls  int
		counts translate.Counts
	}{
		{"enough calls", 4, 7, translate.Counts{Stored: 1, RescuedParts: 1, FormCalls: 2, PartCalls: 4}},
		{"a call too few", 3, 6, translate.Counts{Refused: 1, FormCalls: 2, PartCalls: 3}},
	} {
		s := &stub{script: []translation.Outcome{broken, broken, broken, first, taken, loading, last}}
		set := settings
		set.PartSlots, set.PartCalls = 2, k.most
		q, _, _ := queue(t, newCache(), s, set)
		j := job("en", text)
		j.Slots = 3
		q.Enqueue(j)
		q.Drain(context.Background())
		k.counts.Shown, k.counts.Queued = 1, 1
		if got := q.Counts(); got != k.counts || len(s.asked()) != k.calls {
			t.Errorf("%s: %d calls, counts %+v, want %d and %+v", k.name, len(s.asked()), got, k.calls, k.counts)
		}
	}
}
