package placefacts_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/germany"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func ptr[T any](v T) *T { return &v }

func said[T any](v *T) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprint(*v)
}

// full is a place that states everything.
func full() placefacts.Columns {
	return placefacts.Columns{OpeningHours: ptr("Mo-Fr 08:00-18:00"), Phone: ptr("+49 30 5550100"), Website: ptr("https://example.org/"), Wheelchair: ptr("limited"),
		Fee: ptr("yes"), PriceText: ptr("2 € je Stunde"), Payment: []byte(`{"cash": "yes", "cards": "no"}`), StatedOn: ptr(time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)),
		Kind: []byte(`{"capacity": 40, "capacity_disabled": 0, "max_stay_min": 120, "max_height_cm": 200, "cuisine": "pizza;italian", "lit": "yes"}`)}
}

// TestEachFactStandsByItself: a place that states everything answers
// everything, and each column left out takes only its own fact with it: what is
// not stated is null, never no.
func TestEachFactStandsByItself(t *testing.T) {
	req.Covers(t, "ENV-040")
	read := time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)
	all := full().Read("09", &read)
	if all.Hours.Land != "09" || all.Hours.AsOf != &read || !reflect.DeepEqual(all.Cuisine, []string{"pizza", "italian"}) || !reflect.DeepEqual(all.More, map[string]any{"lit": "yes"}) {
		t.Fatalf("read %+v", all)
	}
	// which facts each column holds, by the field's name
	holds := map[string][]string{"OpeningHours": {"Hours"}, "Phone": {"Phone"}, "Website": {"Website"}, "Wheelchair": {"Wheelchair"}, "Payment": {"Payment"},
		"Kind": {"Spaces", "SpacesDisabled", "MaxStay", "MaxHeight", "Cuisine", "More"}, "StatedOn": {"StatedOn"}, "Fee": nil, "PriceText": nil}
	facts := reflect.TypeFor[placefacts.Facts]()
	for i := range facts.NumField() {
		if reflect.ValueOf(all).Field(i).IsNil() {
			t.Errorf("the full place states no %s", facts.Field(i).Name)
		}
	}
	columns := reflect.TypeFor[placefacts.Columns]()
	for i := range columns.NumField() {
		c := full()
		reflect.ValueOf(&c).Elem().Field(i).SetZero()
		name := columns.Field(i).Name
		gone, known := holds[name]
		if !known {
			t.Fatalf("%s is a column of no fact", name)
		}
		got, want := c.Read("09", &read), all
		for _, g := range gone {
			reflect.ValueOf(&want).Elem().FieldByName(g).SetZero()
		}
		got.Fee, want.Fee = nil, nil
		if !reflect.DeepEqual(got, want) {
			t.Errorf("without %s: %+v, want %+v", name, got, want)
		}
	}
	if got := (placefacts.Columns{}).Read("", nil); !reflect.DeepEqual(got, placefacts.Facts{}) {
		t.Errorf("an empty row states %+v", got)
	}
}

// TestTheFeeInEveryForm: a plain statement, one with its hours or a condition,
// a price, and words that are none of these.
func TestTheFeeInEveryForm(t *testing.T) {
	for _, c := range []struct{ fee, price, want string }{
		{"", "", "none"},
		{"yes", "", "true - - -"}, {"no", "", "false - - -"},
		{"yes", "2 € je Stunde", "true 2 € je Stunde - -"},
		{"yes @ (Mo-Fr 08:00-18:00)", "", "true - Mo-Fr 08:00-18:00 -"},
		{"yes @ Mo-Fr 08:00-18:00", "", "true - Mo-Fr 08:00-18:00 -"},
		{"no @ (stay < 2 hours)", "", "- - - no @ (stay < 2 hours)"},
		{"no @ (Mo-Fr 08:00-18:00)", "", "- - - no @ (Mo-Fr 08:00-18:00)"},
		// a condition that says the opposite: neither yes nor no holds always
		{"yes; no @ (stay < 30 min)", "", "- - - yes; no @ (stay < 30 min)"},
		{"no; yes @ (Mo-Fr 08:00-18:00)", "", "- - - no; yes @ (Mo-Fr 08:00-18:00)"},
		{"yes @ (Mo-Fr 08:00-18:00); no", "", "- - - yes @ (Mo-Fr 08:00-18:00); no"},
		{"yes; yes @ (Mo-Fr 08:00-18:00)", "", "true - - yes; yes @ (Mo-Fr 08:00-18:00)"},
		{"yes;no", "", "- - - yes;no"}, {"no;no", "", "false - - -"},
		{"no", "2 € je Stunde", "- 2 € je Stunde - -"}, {"yes", "kostenlos", "- kostenlos - -"}, {"no", "frei", "false frei - -"},
		{"no @ (Tel. 0171 5550100)", "", "none"}, {"no @ (Tel. 0171 5550100)", "1 €", "true 1 € - -"},
		{"ticket", "1 €", "- 1 € - ticket"},
		{"", "kostenlos", "false kostenlos - -"}, {"", "siehe Aushang", "- siehe Aushang - -"},
		{"", "Info: wart@example.org", "none"},
	} {
		var fee, price *string
		if c.fee != "" {
			fee = &c.fee
		}
		if c.price != "" {
			price = &c.price
		}
		got := "none"
		if f := (placefacts.Columns{Fee: fee, PriceText: price}).Read("", nil).Fee; f != nil {
			got = said(f.Charged) + " " + said(f.Text) + " " + said(f.Hours) + " " + said(f.Condition)
		}
		if got != c.want {
			t.Errorf("%q %q: %s, want %s", c.fee, c.price, got, c.want)
		}
	}
}

// TestAWordNoListNamesIsNeverAnswered: a value of no closed list, a value that
// is no word or number, and a person's detail.
func TestAWordNoListNamesIsNeverAnswered(t *testing.T) {
	for payment, want := range map[string]string{
		`{"cash": "yes", "shells": "yes"}`: "[cash other] []",
		`{"shells": "no"}`:                 "-",
		`{"cash": "perhaps", "app": 1}`:    "-",
		`{"visa": "no", "cash": "no"}`:     "[] [cash visa]",
		`null`:                             "-", `[]`: "-", `{`: "-",
	} {
		got := "-"
		if p := (placefacts.Columns{Payment: []byte(payment)}).Read("", nil).Payment; p != nil {
			got = fmt.Sprint(p.Accepted, " ", p.Refused)
		}
		if got != want {
			t.Errorf("%s: %s, want %s", payment, got, want)
		}
	}
	if f := (placefacts.Columns{Wheelchair: ptr("maybe"), OpeningHours: ptr("Keine Angaben")}).Read("", nil); f.Wheelchair != nil || f.Hours != nil {
		t.Errorf("read %+v", f)
	}
	for kind, want := range map[string]string{
		`{"max_stay": "none", "max_height": "none"}`:                               `- - "unlimited"/-/true -/true [] {}`,
		`{"max_stay": "short", "max_height": "low"}`:                               `- - - - [] {}`,
		`{"max_stay": "none", "max_stay_min": 30}`:                                 `- - "30 min"/30/false - [] {}`,
		`{"max_height": "none", "max_height_cm": 210}`:                             `- - - 210/false [] {}`,
		`{"capacity": -1, "capacity_disabled": 1.5, "max_height_cm": "2 m"}`:       `- - - - [] {}`,
		`{"capacity": 12, "cuisine": " pizza ;; pizza;kebab"}`:                     `12 - - - ["pizza","kebab"] {}`,
		`{"cuisine": 3, "stars": 4, "speciality": "a@example.org", "x": {"a": 1}}`: `- - - - [] {"stars":4}`,
		`{"supervised": true, "level": "-1"}`:                                      `- - - - [] {"level":"-1","supervised":true}`,
	} {
		f := (placefacts.Columns{Kind: []byte(kind)}).Read("", nil)
		stay, height := "-", "-"
		if s := f.MaxStay; s != nil {
			stay = fmt.Sprintf("%q/%s/%v", s.Text, said(s.Minutes), s.Unlimited)
		}
		if h := f.MaxHeight; h != nil {
			height = fmt.Sprintf("%s/%v", said(h.Centimetres), h.Unlimited)
		}
		cuisine, _ := json.Marshal(append([]string{}, f.Cuisine...))
		more := []byte("{}")
		if f.More != nil {
			more, _ = json.Marshal(f.More)
		}
		if got := fmt.Sprintf("%s %s %s %s %s %s", said(f.Spaces), said(f.SpacesDisabled), stay, height, cuisine, more); got != want {
			t.Errorf("%s: %s, want %s", kind, got, want)
		}
	}
}

// TestLandOf: every Land's extract names its Land; none, or a word that is no
// Land, names none.
func TestLandOf(t *testing.T) {
	n := 0
	germany.LandOf(func(l germany.Land) bool {
		n++
		if got := placefacts.LandOf(&l.Slug); got != l.Key {
			t.Errorf("%s: %s", l.Slug, got)
		}
		return false
	})
	if n != 16 || placefacts.LandOf(nil) != "" || placefacts.LandOf(ptr("atlantis")) != "" {
		t.Errorf("%d Länder", n)
	}
}

// TestCommonKeepsWhatNoneContradicts: of the rows of one place a fact stays
// where all that state it agree.
func TestCommonKeepsWhatNoneContradicts(t *testing.T) {
	all := full().Read("09", nil)
	if got := placefacts.Common([]placefacts.Facts{{}, all, all}); !reflect.DeepEqual(got, all) {
		t.Errorf("alike: %+v", got)
	}
	other := (placefacts.Columns{OpeningHours: ptr("24/7"), Phone: ptr("+49 30 5550101"), Website: ptr("https://example.com/"), Wheelchair: ptr("no"), Fee: ptr("no"),
		Payment: []byte(`{"app": "yes"}`), StatedOn: ptr(time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC)),
		Kind: []byte(`{"capacity": 4, "capacity_disabled": 1, "max_stay_min": 12, "max_height_cm": 20, "cuisine": "thai", "lit": "no"}`)}).Read("09", nil)
	for name, rows := range map[string][]placefacts.Facts{"two": {all, other}, "three": {all, other, all}, "none": nil} {
		if got := placefacts.Common(rows); !reflect.DeepEqual(got, placefacts.Facts{}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// TestNoContactDetailLeavesByAnyFact: whatever a column holds, no mobile number
// and no e-mail address leaves, and a web page is a page.
func TestNoContactDetailLeavesByAnyFact(t *testing.T) {
	req.Covers(t, "SEC-030")
	for _, bad := range []string{"+491715550100", "0171 5550100", "+49 171 5550100; +49 30 5550100", "wart@example.org", "mailto:wart@example.org", "https://example.org/wart@example.org",
		"https://wa.me/491715550100", "Mo-Fr 08:00-18:00 \"0171 5550100\""} {
		quoted, _ := json.Marshal(bad)
		got := placefacts.Columns{OpeningHours: &bad, Phone: &bad, Website: &bad, Fee: &bad, PriceText: &bad,
			Kind: []byte(`{"access_condition": ` + string(quoted) + `, "cuisine": ` + string(quoted) + `, "lit": "yes"}`)}.Read("", nil)
		if want := (placefacts.Facts{More: map[string]any{"lit": "yes"}}); !reflect.DeepEqual(got, want) {
			t.Errorf("%q leaves in %+v", bad, got)
		}
	}
	for address, given := range map[string]bool{"https://example.org/a?b=1": true, "http://example.org": true, "tel:+49305550100": false, "www.example.org": false,
		"javascript:alert(1)": false, "https://example.org/a b": false, "": false} {
		if got := (placefacts.Columns{Website: &address}).Read("", nil).Website; (got != nil) != given {
			t.Errorf("%q given %v", address, got != nil)
		}
	}
	for _, number := range []string{"+49305550100", "+49 30 5550100; +49 30 5550200", "+43 1 5550100"} {
		if got := (placefacts.Columns{Phone: &number}).Read("", nil).Phone; got == nil {
			t.Errorf("%q is not given", number)
		}
	}
}

// TestNoTimeAndNoHeightIsNotStated: zero minutes or centimetres says nothing;
// no space for disabled drivers is a fact.
func TestNoTimeAndNoHeightIsNotStated(t *testing.T) {
	got := placefacts.Columns{Kind: []byte(`{"max_stay_min": 0, "max_height_cm": 0, "capacity_disabled": 0}`)}.Read("", nil)
	if got.MaxStay != nil || got.MaxHeight != nil || got.SpacesDisabled == nil || *got.SpacesDisabled != 0 || got.More != nil {
		t.Errorf("read %+v", got)
	}
}
