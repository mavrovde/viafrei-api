package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The service holds no fuel provider's key: no setting names one, so the
// fuel board (and every fuel read) never reads it (FB7). The words are the
// provider's and its register's, in any case.
func TestNoSettingHoldsAFuelProvidersKey(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	var walk func(t reflect.Type, path string)
	n := 0
	walk = func(typ reflect.Type, path string) {
		for i := range typ.NumField() {
			f := typ.Field(i)
			name := path + "." + f.Tag.Get("koanf")
			n++
			for _, w := range []string{"tanker", "mtsk", "mts-k"} {
				if strings.Contains(strings.ToLower(name+" "+f.Name), w) {
					t.Errorf("setting %s names a fuel provider", name)
				}
			}
			ft := f.Type
			for ft.Kind() == reflect.Pointer || ft.Kind() == reflect.Slice || ft.Kind() == reflect.Map {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft.PkgPath() == typ.PkgPath() {
				walk(ft, name)
			}
		}
	}
	walk(reflect.TypeOf(*config.Defaults()), "")
	if n < 50 {
		t.Fatalf("only %d settings walked; the walk did not read the configuration", n)
	}
}
