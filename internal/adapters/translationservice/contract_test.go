package translationservice

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// schema is as much of the service's description as its schemas use. The file
// is api/openapi.json of mavrovde/viafrei-translator, byte for byte.
type schema struct {
	Ref        string             `json:"$ref"`
	Type       string             `json:"type"`
	Required   []string           `json:"required"`
	Properties map[string]*schema `json:"properties"`
	Items      *schema            `json:"items"`
	Enum       []string           `json:"enum"`
	Minimum    *float64           `json:"minimum"`
	Maximum    *float64           `json:"maximum"`
	MinItems   int                `json:"minItems"`
	MinLength  int                `json:"minLength"`
}

type description struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas map[string]*schema `json:"schemas"`
	} `json:"components"`
}

func contract(t *testing.T) *description {
	t.Helper()
	raw, err := os.ReadFile("testdata/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var d description
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return &d
}

// check says where v is not what the schema of name allows; a field it does not
// know is a fault too.
func (d *description) check(name string, raw []byte) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	return d.valid(d.Components.Schemas[name], v, name)
}

func (d *description) valid(s *schema, v any, at string) error {
	if s.Ref != "" {
		s = d.Components.Schemas[s.Ref[strings.LastIndex(s.Ref, "/")+1:]]
	}
	bad := func(why string) error { return fmt.Errorf("%s: %s", at, why) }
	switch v := v.(type) {
	case map[string]any:
		if s.Type != "object" {
			return bad("an object")
		}
		for _, r := range s.Required {
			if _, ok := v[r]; !ok {
				return bad("no " + r)
			}
		}
		for k, one := range v {
			if s.Properties[k] == nil {
				return bad("unknown field " + k)
			}
			if err := d.valid(s.Properties[k], one, at+"."+k); err != nil {
				return err
			}
		}
	case []any:
		if s.Type != "array" || len(v) < s.MinItems {
			return bad("a list, or too short")
		}
		for i, one := range v {
			if err := d.valid(s.Items, one, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	case string:
		if s.Type != "string" || len(v) < s.MinLength || s.Enum != nil && !slices.Contains(s.Enum, v) {
			return bad("text " + v)
		}
	case float64:
		if s.Type != "number" && (s.Type != "integer" || v != float64(int64(v))) || s.Minimum != nil && v < *s.Minimum || s.Maximum != nil && v > *s.Maximum {
			return bad(fmt.Sprint("number ", v))
		}
	case bool:
		if s.Type != "boolean" {
			return bad("a truth value")
		}
	default:
		return bad("null")
	}
	return nil
}

// The client knows every field, kind, state and language the service's
// description names, and none beside them: a new one there is a decision here.
func TestTheClientSpeaksTheServicesContract(t *testing.T) {
	d := contract(t)
	for name, v := range map[string]any{"Request": request{}, "Text": text{}, "Names": names{}, "Point": point{}, "Response": response{}, "Translated": translated{}, "Landings": landings{}} {
		var have, want []string
		for f := range reflect.TypeOf(v).Fields() {
			have = append(have, strings.Split(f.Tag.Get("json"), ",")[0])
		}
		for k := range d.Components.Schemas[name].Properties {
			want = append(want, k)
		}
		slices.Sort(have)
		slices.Sort(want)
		if !slices.Equal(have, want) {
			t.Errorf("%s: the client has %v, the service %v", name, have, want)
		}
	}
	kinds := d.Components.Schemas["Text"].Properties["kind"].Enum
	for _, k := range []translation.Kind{translation.KindMessage, translation.KindBeside, translation.KindPlace, translation.KindWords, translation.KindHours, translation.KindAlert} {
		if !slices.Contains(kinds, string(k)) {
			t.Errorf("the service knows no kind %s", k)
		}
	}
	for _, state := range d.Components.Schemas["Translated"].Properties["state"].Enum {
		if _, ok := (translated{State: state, Text: "x"}).told("en"); !ok {
			t.Errorf("the client does not read the state %s", state)
		}
	}
	langs := d.Components.Schemas["Request"].Properties["lang"].Enum
	for lang := range translation.Routes {
		if !slices.Contains(langs, lang) {
			t.Errorf("the service does not translate into %s", lang)
		}
	}
	for path, method := range map[string]string{"/v1/translate": "post", "/v1/landings": "get"} {
		if d.Paths[path][method] == nil {
			t.Errorf("no %s %s", method, path)
		}
	}
}
