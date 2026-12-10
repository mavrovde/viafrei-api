//go:build integration

package store_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"
)

// trFeed is a family of the register published under licence with
// attribution.
func trFeed(key, licence, attribution string) string {
	return fmt.Sprintf(`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, licence_label, attribution, cadence_s)
		 values ('%s', 'p', '%s', 'translation-test', '%s', '%s', 300)`, key, key, licence, attribution)
}

func trKey(n int) string { return fmt.Sprintf("%064x", n) }

// One read answers the cached sentences of the language and model asked,
// by key, and the families asked whose licence permits a translation: one
// the register publishes under an adaptation licence, under GeoNutzV only
// where its attribution notes the change, never one under a licence that
// permits none, nor one the settings name untranslated, nor one the
// register does not know.
func TestTheTranslationReadAnswersTheCacheAndThePermittedFamilies(t *testing.T) {
	const model = "api+opus-mt-de-fr@0123456789ab"
	st, _ := private(t,
		// Until the pin carries viafrei-database 0373, which grants it.
		`grant select on public.translation_cache to api_reader`,
		trFeed("tr_by", "dl-de/by-2-0", "Quelle: Land"),
		trFeed("tr_geo_noted", "GeoNutzV", "Quelle: BKG, Daten verändert"),
		trFeed("tr_geo", "GeoNutzV", "Quelle: BKG"),
		trFeed("tr_nc", "CC BY-NC 4.0", "Quelle: Stadt"),
		trFeed("tr_denied", "CC0 1.0", "Quelle: RVWD"),
		fmt.Sprintf(`insert into public.translation_cache (key, lang, model, text) values
		 ('%s', 'fr', '%s', 'Bouchon.'), ('%s', 'fr', '%s', 'Fermée.'),
		 ('%s', 'fr', 'api+other-model', 'Autre.'), ('%s', 'es', '%s', 'Cerrada.'), ('%s', 'fr', '%s', 'Pas demandé.')`,
			trKey(1), model, trKey(2), model, trKey(3), trKey(2), model, trKey(9), model),
	)
	cached, families, err := st.Translations(bounded(t), "fr", model, []string{trKey(1), trKey(2), trKey(3), trKey(4)},
		[]string{"tr_by", "tr_geo_noted", "tr_geo", "tr_nc", "tr_denied", "tr_absent"}, []string{"tr_denied"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{trKey(1): "Bouchon.", trKey(2): "Fermée."}; !maps.Equal(cached, want) {
		t.Errorf("cached %v, want %v", cached, want)
	}
	slices.Sort(families)
	if want := []string{"tr_by", "tr_geo_noted"}; !slices.Equal(families, want) {
		t.Errorf("families %v, want %v", families, want)
	}

	cached, families, err = st.Translations(bounded(t), "fr", model, []string{}, []string{}, []string{})
	if err != nil || len(cached) != 0 || len(families) != 0 {
		t.Errorf("nothing asked: %v %v %v", cached, families, err)
	}
}
