package rules

import (
	"regexp"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// What a translation of a rule must have as the German has it: every number,
// and every reference to a provision or a register's name.
var (
	figures   = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	citations = regexp.MustCompile(`§ \d+ Abs\. \d+|DIN \d+|3PMSF|M\+S|CHAdeMO|CCS2|Feinstaubplakette|ASFINAG|ch\.ch|CO₂|‰|€`)
)

func sorted(re *regexp.Regexp, s string) []string {
	out := re.FindAllString(s, -1)
	slices.Sort(out)
	return out
}

func TestACuratedRuleKeepsItsNumbersAndReferences(t *testing.T) {
	req.Covers(t, "FR-RULES-001")
	if len(theTexts) < 100 {
		t.Fatalf("%d texts", len(theTexts))
	}
	for de, e := range theTexts {
		if len(e) != len(TextLanguages)+1 {
			t.Errorf("%q has %d languages", de, len(e))
		}
		for _, lang := range TextLanguages {
			if got, want := sorted(figures, e[lang]), sorted(figures, de); !slices.Equal(got, want) {
				t.Errorf("%s: the numbers %v of %q, want %v", lang, got, e[lang], want)
			}
			for _, c := range slices.Compact(sorted(citations, de)) {
				if !regexp.MustCompile(regexp.QuoteMeta(c)).MatchString(e[lang]) {
					t.Errorf("%s: %q does not say %s", lang, e[lang], c)
				}
			}
		}
	}
}

func TestATextTableIsWholeOrRefused(t *testing.T) {
	req.Covers(t, "FR-RULES-001")
	whole := `{"de": "a", "ru": "b", "bg": "c", "uk": "d", "ro": "e", "tr": "f"}`
	if got, err := loadTexts([]byte("[" + whole + "]")); err != nil || got["a"]["tr"] != "f" {
		t.Errorf("a whole table: %v %v", got, err)
	}
	for name, raw := range map[string]string{
		"no list": `{}`, "twice": "[" + whole + "," + whole + "]", "no German": `[{"ru": "b"}]`,
		"a language left out": `[{"de": "a", "ru": "b", "bg": "c", "uk": "d", "ro": "e"}]`,
	} {
		if got, err := loadTexts([]byte(raw)); err == nil {
			t.Errorf("%s was read: %v", name, got)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("a broken table did not stop the start")
		}
	}()
	mustTexts([]byte(`{}`))
}

func TestATopicIsToldInTheLanguageAsked(t *testing.T) {
	req.Covers(t, "FR-RULES-001")
	const held = "Außerorts 100 km/h für Pkw und Krafträder."
	topic := func(lang string) Topic {
		v := Topic{German: "Maut", Rules: []Rule{{German: RuleWords{Text: held, Note: "Österreich", ToVerify: "neu"}}, {German: RuleWords{Text: "Eine geänderte Regel."}}}}
		v.Translate(lang)
		return v
	}
	v := topic("tr")
	done := func(r *translation.Result, text string) bool {
		return r != nil && r.State == translation.Done && r.Lang == "tr" && r.Text == text && !r.Machine
	}
	if r := v.Rules[0]; !done(v.TitleTranslation, "Geçiş ücreti") || !done(r.TextTranslation, theTexts[held]["tr"]) || !done(r.NoteTranslation, "Avusturya") {
		t.Errorf("held texts: %+v", v)
	}
	// a wording the table does not hold is never guessed
	if d, e := v.Rules[0].VerifyTranslation, v.Rules[1].TextTranslation; d == nil || d.State != translation.None || e == nil || e.State != translation.None || e.Text != "" {
		t.Errorf("texts not held: %+v, %+v", d, e)
	}
	if r := v.Rules[1]; r.NoteTranslation != nil || r.VerifyTranslation != nil {
		t.Errorf("a rule without a note: %+v", r)
	}
	for _, lang := range []string{"de", "en", "fr"} {
		if v := topic(lang); v.TitleTranslation != nil || v.Rules[0].TextTranslation != nil {
			t.Errorf("%s: %+v", lang, v)
		}
	}
}

// FuzzLoadTexts (TEST-006, TST-016): any bytes are read without a crash, to a
// table or an error, never both, never neither.
func FuzzLoadTexts(f *testing.F) {
	for _, s := range []string{string(textsJSON), `[]`, `{`, `[{"de":"a"}]`, `[{"de":1}]`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, err := loadTexts(raw)
		if (got == nil) == (err == nil) {
			t.Fatalf("%q: a table %v, error %v", raw, got != nil, err)
		}
	})
}
