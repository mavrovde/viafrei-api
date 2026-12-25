// Package translationservice is the client of the translation service, by the
// contract the service publishes (testdata/openapi.json is a copy): one POST
// /v1/translate for all texts of an answer, and GET /v1/landings for the
// pending ones worth telling anew.
//
// An answer never depends on it: a call ends at its deadline, whatever it
// waits for, and every answer that is not the contract's is a failure with a
// reason. After some failures in a row none is asked for a while (Service).
// No log line and no error holds a text.
package translationservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// The reasons the service did not answer: no answer within the time, none at
// all, no time left of an answer's, too many requests at once, another answer than 200, and one that is not
// the contract's.
const (
	reasonTimeout     = "timeout"
	reasonUnreachable = "unreachable"
	reasonBusy        = "busy"
	reasonStatus      = "status"
	reasonMalformed   = "malformed"
	reasonPaused      = "paused"
	reasonSpent       = "spent"
)

// Failure says why the service did not answer; Status is the answer's when it
// gave one.
type Failure struct {
	Reason string
	Status int
}

func (f *Failure) Error() string {
	if f.Status != 0 {
		return "translation service: " + f.Reason + " " + strconv.Itoa(f.Status)
	}
	return "translation service: " + f.Reason
}

type request struct {
	Lang     string `json:"lang,omitempty"`
	Purpose  string `json:"purpose"`
	BudgetMs int64  `json:"budgetMs"`
	Texts    []text `json:"texts"`
}

type text struct {
	ID        string   `json:"id"`
	Text      string   `json:"text"`
	Lines     []string `json:"lines,omitempty"`
	Under     string   `json:"under,omitempty"`
	Kind      string   `json:"kind"`
	Authors   []string `json:"authors"`
	Names     names    `json:"names"`
	Point     *point   `json:"point,omitempty"`
	AskStreet bool     `json:"askStreet,omitempty"`
}

type names struct {
	Road      string `json:"road,omitempty"`
	Section   string `json:"section,omitempty"`
	Direction string `json:"direction,omitempty"`
	Place     string `json:"place,omitempty"`
	Junction  string `json:"junction,omitempty"`
}

type point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type response struct {
	Edition string       `json:"edition"`
	Texts   []translated `json:"texts"`
}

type translated struct {
	ID      string   `json:"id"`
	State   string   `json:"state"`
	Text    string   `json:"text"`
	Machine bool     `json:"machine"`
	Terms   []string `json:"terms"`
	LeftOut bool     `json:"leftOut"`
	Ticket  string   `json:"ticket"`
}

type landings struct {
	Next   *string  `json:"next"`
	All    bool     `json:"all"`
	Landed []string `json:"landed"`
}

// client speaks the contract.
type client struct {
	base string
	set  Settings
	http *http.Client
}

// stateNames is the service's state of a text nothing of which is translated.
const stateNames = "names"

// translate asks for texts in lang, in requests of at most
// Settings.TextsMax, and says whether it sent any. A text longer than Settings.TextMax is not sent: it stays
// German.
func (c *client) translate(ctx context.Context, lang string, asked []translation.Asked, budget time.Duration) ([]translation.Told, bool, *Failure) {
	out := make([]translation.Told, len(asked))
	var texts []text
	var at []int
	for i, a := range asked {
		if c.tooLong(a) {
			out[i].Result = &translation.Result{State: translation.None, Lang: lang, Terms: []string{}, LeftOut: true}
			continue
		}
		texts, at = append(texts, textOf(len(texts), a)), append(at, i)
	}
	for from := 0; from < len(texts); from += c.set.TextsMax {
		part := texts[from:min(from+c.set.TextsMax, len(texts))]
		got, f := c.ask(ctx, lang, part, budget)
		if f != nil {
			return nil, true, f
		}
		for k, t := range got {
			told, ok := t.told(lang)
			if !ok || t.ID != part[k].ID {
				return nil, true, &Failure{Reason: reasonMalformed}
			}
			out[at[from+k]] = told
		}
	}
	return out, len(texts) > 0, nil
}

// ask is one request of an answer's texts: as many are answered.
func (c *client) ask(ctx context.Context, lang string, texts []text, budget time.Duration) ([]translated, *Failure) {
	var got response
	f := c.call(ctx, http.MethodPost, "/v1/translate", request{Lang: lang, Purpose: "answer", BudgetMs: max(1, budget.Milliseconds()), Texts: texts}, &got)
	if f == nil && len(got.Texts) != len(texts) {
		f = &Failure{Reason: reasonMalformed}
	}
	return got.Texts, f
}

// early hands over the new messages: the newest Settings.TextsMax of them.
func (c *client) early(ctx context.Context, asked []translation.Asked) *Failure {
	texts := []text{}
	for _, a := range asked {
		if len(texts) < c.set.TextsMax && !c.tooLong(a) {
			texts = append(texts, textOf(len(texts), a))
		}
	}
	return c.call(ctx, http.MethodPost, "/v1/translate", request{Purpose: "early", BudgetMs: c.set.EarlyTimeout.Milliseconds(), Texts: texts}, &response{})
}

// landings are the tickets that landed since the answer after was given.
func (c *client) landings(ctx context.Context, after string) (landings, *Failure) {
	var got landings
	f := c.call(ctx, http.MethodGet, "/v1/landings?after="+url.QueryEscape(after), nil, &got)
	if f == nil && got.Next == nil {
		f = &Failure{Reason: reasonMalformed}
	}
	return got, f
}

func (c *client) tooLong(a translation.Asked) bool {
	lines := 0
	for _, l := range a.Lines {
		lines += utf8.RuneCountInString(l)
	}
	return utf8.RuneCountInString(a.Text)+utf8.RuneCountInString(a.Under) > c.set.TextMax || lines > c.set.TextMax
}

func textOf(id int, a translation.Asked) text {
	t := text{ID: strconv.Itoa(id), Text: a.Text, Lines: a.Lines, Under: a.Under, Kind: string(a.Kind), Authors: a.Authors, AskStreet: a.AskStreet,
		Names: names{Road: a.Row.Road, Section: a.Row.Section, Direction: a.Row.Direction, Place: a.Row.Place, Junction: a.Row.Junction}}
	if a.At != nil {
		t.Point = &point{Lat: a.At.Lat, Lon: a.At.Lon}
	}
	return t
}

// told is the answer for one text; false when it is none of the contract's.
func (t translated) told(lang string) (translation.Told, bool) {
	r := &translation.Result{State: translation.State(t.State), Lang: lang, Terms: append([]string{}, t.Terms...)}
	switch r.State {
	case translation.Done:
		r.Text, r.Machine = t.Text, t.Machine
		return translation.Told{Result: r}, strings.TrimSpace(t.Text) != ""
	case translation.Pending, translation.None:
		r.LeftOut = t.LeftOut
		return translation.Told{Result: r, Ticket: t.Ticket}, true
	case stateNames:
		return translation.Told{}, true
	}
	return translation.Told{}, false
}

// call sends body (nil: none) and reads the answer into out.
func (c *client) call(ctx context.Context, method, path string, body, out any) *Failure {
	var sent io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return &Failure{Reason: reasonMalformed} // a point that is no number
		}
		sent = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(ctx, method, c.base+path, sent)
	if err != nil {
		return &Failure{Reason: reasonUnreachable}
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(r)
	if err != nil {
		return failed(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, c.set.BodyMax))
	switch {
	case res.StatusCode == http.StatusServiceUnavailable:
		return &Failure{Reason: reasonBusy, Status: res.StatusCode}
	case res.StatusCode != http.StatusOK:
		return &Failure{Reason: reasonStatus, Status: res.StatusCode}
	case err != nil:
		return failed(err)
	case json.Unmarshal(raw, out) != nil: // one cut at BodyMax too
		return &Failure{Reason: reasonMalformed}
	}
	return nil
}

// failed is a call that brought no answer.
func failed(err error) *Failure {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Failure{Reason: reasonTimeout}
	}
	return &Failure{Reason: reasonUnreachable}
}

// noRedirect keeps the texts from being sent anywhere but to the service.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// Settings bound the client (translation.service_*).
type Settings struct {
	// Budget is the time the service is told to answer in, Timeout how long
	// an answer waits for it, all its steps together, EarlyTimeout how long the pass over the new
	// messages does.
	Budget, Timeout, EarlyTimeout time.Duration
	// Failures in a row stop the asking for Pause; then one answer asks, and
	// its failure stops it again.
	Failures int
	Pause    time.Duration
	// Poll is the time between two askings for landings, StatsEvery between
	// two lines of counts (0: none).
	Poll, StatsEvery time.Duration
	// TextsMax and TextMax bound a request, BodyMax an answer's bytes,
	// TicketsMax the landed tickets remembered.
	TextsMax, TextMax, TicketsMax int
	BodyMax                       int64
}
