package features

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// statesGolden is what this test reads of test/parity/translation/golden.json:
// the messages' rows, and the platform's place render's translation step
// run on one of them per case (gen.mjs).
type statesGolden struct {
	Messages []struct {
		Text string `json:"text"`
		Item struct {
			Road, Section, Direction, Junction, NearStreet *string
		} `json:"item"`
		Place *string `json:"place"`
	} `json:"messages"`
	States []struct {
		Name    string            `json:"name"`
		Message int               `json:"message"`
		Lang    string            `json:"lang"`
		Queue   bool              `json:"queue"`
		Cache   map[string]string `json:"cache"`
		Reads   []struct {
			Model string
			Keys  []string
		} `json:"reads"`
		Result struct {
			State   string  `json:"state"`
			Text    *string `json:"text"`
			Machine *bool   `json:"machine"`
		} `json:"result"`
		Jobs []struct {
			Key, Lang, Masked string
			Slots             int
		} `json:"jobs"`
	} `json:"states"`
}

// TestTheTranslationStatesAreThePlatforms: for each case of the golden
// (done from the template table, done from the cache through the English
// pivot, pending, pending with one sentence held, none without a fill, and
// a cached translation that doubles a placeholder, refused and pending
// again), the API answers the state, the text and the machine mark the
// platform answers, reads the cache under its model value and keys, and
// hands the fill the very masked sentences it hands its queue.
func TestTheTranslationStatesAreThePlatforms(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/translation/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g statesGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.States) < 7 {
		t.Fatalf("%d cases", len(g.States))
	}
	for _, c := range g.States {
		m := g.Messages[c.Message]
		row := translation.Row{Road: deref(m.Item.Road), Place: deref(m.Place), Junction: deref(m.Item.Junction),
			NearStreet: deref(m.Item.NearStreet), Section: deref(m.Item.Section), Direction: deref(m.Item.Direction)}
		cache := &cacheFake{rows: c.Cache, allowed: []string{"r1"}}
		var fill TranslationFill
		f := &fillFake{}
		if c.Queue {
			fill = f
		}
		s := translating(cache, fill)
		got := s.translate(WithMessageLanguage(context.Background(), c.Lang), []translation.Message{{Text: m.Text, Authors: []string{"r1"}, Row: row}})[0]
		want := translation.Result{State: translation.State(c.Result.State), Lang: c.Lang, Text: deref(c.Result.Text), Machine: c.Result.Machine != nil && *c.Result.Machine}
		if got == nil || *got != want {
			t.Errorf("%s: %+v, the platform %+v", c.Name, got, want)
		}
		for _, r := range c.Reads {
			if cache.got.model != r.Model || !slices.Equal(cache.got.keys, r.Keys) {
				t.Errorf("%s: read %q %q, the platform %q %q", c.Name, cache.got.model, cache.got.keys, r.Model, r.Keys)
			}
		}
		jobs := make([]translation.Job, len(c.Jobs))
		for i, j := range c.Jobs {
			jobs[i] = translation.Job{Key: j.Key, Lang: j.Lang, Text: j.Masked, Slots: j.Slots}
		}
		if !slices.Equal(f.jobs, jobs) && (len(f.jobs) > 0 || len(jobs) > 0) {
			t.Errorf("%s: jobs %+v, the platform %+v", c.Name, f.jobs, jobs)
		}
	}
}
