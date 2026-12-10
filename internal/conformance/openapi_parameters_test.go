package conformance_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// duplicateParameters are the operations of an OpenAPI document that
// declare one parameter (the same name in the same place) more than once
// in one list, the operation's or its path item's: OpenAPI 3.1 requires
// the pair to be unique in each, and a client generated from the document
// gets two fields for one query parameter. An operation's parameter that
// overrides the path item's is allowed.
func duplicateParameters(doc []byte) ([]string, error) {
	type param struct {
		Name string `json:"name"`
		In   string `json:"in"`
	}
	var d struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(doc, &d); err != nil {
		return nil, err
	}
	var out []string
	twice := func(where string, ps []param) {
		seen := map[param]int{}
		for _, p := range ps {
			seen[p]++
		}
		for p, n := range seen {
			if n > 1 {
				out = append(out, fmt.Sprintf("%s declares the %s parameter %s %d times", where, p.In, p.Name, n))
			}
		}
	}
	for path, item := range d.Paths {
		if raw, ok := item["parameters"]; ok {
			var shared []param
			if err := json.Unmarshal(raw, &shared); err != nil {
				return nil, fmt.Errorf("%s parameters: %w", path, err)
			}
			twice("the path item "+path, shared)
		}
		for method, raw := range item {
			if method == "parameters" || !strings.HasPrefix(string(raw), "{") {
				continue
			}
			var op struct {
				ID     string  `json:"operationId"`
				Params []param `json:"parameters"`
			}
			if err := json.Unmarshal(raw, &op); err != nil {
				return nil, fmt.Errorf("%s %s: %w", method, path, err)
			}
			twice(fmt.Sprintf("%s (%s %s)", op.ID, strings.ToUpper(method), path), op.Params)
		}
	}
	slices.Sort(out)
	return out, nil
}

// TestNoOperationDeclaresAParameterTwice holds api/openapi.json to unique
// parameters per operation: getMapRailDelays once declared lang twice, its
// input's own and the one every keyed read takes.
func TestNoOperationDeclaresAParameterTwice(t *testing.T) {
	req.Covers(t, "TEST-003")
	doc := []byte(readText(t, "api", "openapi.json"))
	found, err := duplicateParameters(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Error(f)
	}
	// The check can say no: a planted second lang on an operation, and a
	// second id on a path item, are each reported.
	planted := map[string]string{
		"on the operation": `{"paths":{"/v1/x":{"get":{"operationId":"getX","parameters":[{"name":"lang","in":"query"},{"name":"lang","in":"query"}]}}}}`,
		"on the path item": `{"paths":{"/v1/x/{id}":{"parameters":[{"name":"id","in":"path"},{"name":"id","in":"path"}],"get":{"operationId":"getX"}}}}`,
	}
	for name, d := range planted {
		got, err := duplicateParameters([]byte(d))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != 1 {
			t.Errorf("%s: planted and reported %d times: %v", name, len(got), got)
		}
	}
	// The same name in another place is two parameters, and an
	// operation's parameter may override its path item's.
	for name, d := range map[string]string{
		"another place": `{"paths":{"/v1/x":{"get":{"operationId":"getX","parameters":[{"name":"lang","in":"query"},{"name":"lang","in":"header"}]}}}}`,
		"an override":   `{"paths":{"/v1/x/{id}":{"parameters":[{"name":"id","in":"path"}],"get":{"operationId":"getX","parameters":[{"name":"id","in":"path"}]}}}}`,
	} {
		if got, err := duplicateParameters([]byte(d)); err != nil || len(got) != 0 {
			t.Errorf("%s: reported %v (%v)", name, got, err)
		}
	}
}
