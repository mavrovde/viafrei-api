package translation

import (
	"strings"
	"testing"
)

// A broken glossary is refused at load, so the package does not start:
// unreadable, empty, a term without German words or short of a language,
// a language no pack serves, an empty word, a word of a code's shape, an
// empty or doubled German word, in any case.
func TestABrokenGlossaryIsRefused(t *testing.T) {
	packs := map[string]Pack{"en": {}, "fr": {}}
	ok := `{"key":"jam","de":["Stau"],"terms":{"en":"jam","fr":"bouchon"}}`
	for name, raw := range map[string]string{
		"json":       `{`,
		"empty":      `{"terms":[]}`,
		"no German":  `{"terms":[{"key":"jam","de":[],"terms":{"en":"jam","fr":"bouchon"}}]}`,
		"short":      `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":"jam"}}]}`,
		"unknown":    `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":"jam","xx":"bouchon"}}]}`,
		"blank":      `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":" ","fr":"bouchon"}}]}`,
		"code":       `{"terms":[{"key":"jam","de":["Stau"],"terms":{"en":"abnormalTraffic","fr":"bouchon"}}]}`,
		"empty de":   `{"terms":[{"key":"jam","de":[""],"terms":{"en":"jam","fr":"bouchon"}}]}`,
		"doubled de": `{"terms":[` + ok + `,` + ok + `]}`,
		"case de":    `{"terms":[{"key":"jam","de":["Stau","STAU"],"terms":{"en":"jam","fr":"bouchon"}}]}`,
	} {
		if _, err := loadGlossary([]byte(raw), packs); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	g, err := loadGlossary([]byte(`{"terms":[`+ok+`]}`), packs)
	if err != nil || len(g.terms) != 1 || g.byDe["stau"].Terms["fr"] != "bouchon" {
		t.Fatalf("%+v %v", g, err)
	}
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(error).Error(), "no term") {
			t.Errorf("must: %v", r)
		}
	}()
	mustGlossary([]byte(`{"terms":[]}`), packs)
}
