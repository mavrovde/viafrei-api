//go:build integration

package store_test

import (
	"fmt"
	"maps"
	"testing"
)

func trKey(n int) string { return fmt.Sprintf("%064x", n) }

// One read answers the cached sentences of the language and model asked,
// by key: never a row of another language or model, nor one not asked.
func TestTheTranslationReadAnswersTheCache(t *testing.T) {
	const model = "opus-mt-de-fr@0123456789ab"
	st, _ := private(t,
		fmt.Sprintf(`insert into public.translation_cache (key, lang, model, text) values
		 ('%s', 'fr', '%s', 'Bouchon.'), ('%s', 'fr', '%s', 'Fermée.'),
		 ('%s', 'fr', 'other-model', 'Autre.'), ('%s', 'es', '%s', 'Cerrada.'), ('%s', 'fr', '%s', 'Pas demandé.')`,
			trKey(1), model, trKey(2), model, trKey(3), trKey(2), model, trKey(9), model),
	)
	cached, err := st.Translations(bounded(t), "fr", model, []string{trKey(1), trKey(2), trKey(3), trKey(4)})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{trKey(1): "Bouchon.", trKey(2): "Fermée."}; !maps.Equal(cached, want) {
		t.Errorf("cached %v, want %v", cached, want)
	}
	cached, err = st.Translations(bounded(t), "fr", model, []string{})
	if err != nil || len(cached) != 0 {
		t.Errorf("nothing asked: %v %v", cached, err)
	}
}
