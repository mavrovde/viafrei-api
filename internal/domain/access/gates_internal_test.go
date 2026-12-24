package access

import (
	"reflect"
	"testing"
)

// Every field of Terms takes part in the register comparison: a field added
// to Terms without it would let a changed register keep its old gates.
func TestEveryTermsFieldTakesPartInTheRegisterComparison(t *testing.T) {
	base := Terms{Family: "f", Domain: "d", UseClasses: []UseClass{"consumer"}, Version: "v", Audience: AudiencePublic}
	typ := reflect.TypeFor[Terms]()
	for i := range typ.NumField() {
		changed := base
		changed.UseClasses = []UseClass{"consumer"}
		f := reflect.ValueOf(&changed).Elem().Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString(f.String() + "x")
		case reflect.Bool:
			f.SetBool(!f.Bool())
		case reflect.Slice:
			f.Set(reflect.Append(f, reflect.ValueOf("commercial").Convert(f.Type().Elem())))
		default:
			t.Fatalf("field %s of kind %s: teach this test and sameTerms about it", typ.Field(i).Name, f.Kind())
		}
		if sameTerms(base, changed) {
			t.Errorf("a change to %s leaves the terms the same", typ.Field(i).Name)
		}
	}
	if !sameTerms(base, Terms{Family: "f", Domain: "d", UseClasses: []UseClass{"consumer"}, Version: "v", Audience: AudiencePublic}) {
		t.Error("equal terms compare unequal")
	}
}

// No two profiles share a key: each part is written with its length, and
// the accepted terms are named by their place in the register.
func TestProfileKeysDoNotCollide(t *testing.T) {
	reg := []Terms{
		{Family: "a", AcceptanceRequired: true, Version: "t1"},
		{Family: "b", Version: "t2"},
		{Family: "c", AcceptanceRequired: true, Version: "t3"},
	}
	profiles := []struct {
		plan     Plan
		aud      Audience
		accepted []string
	}{
		{Plan{UseClass: "consumer", Sources: []string{"ab"}}, AudiencePublic, nil},
		{Plan{UseClass: "consumer", Sources: []string{"a", "b"}}, AudiencePublic, nil},
		{Plan{UseClass: "consumerpublic", Sources: []string{"ab"}}, "", nil},
		{Plan{UseClass: "consumer", Sources: nil}, AudiencePublic, nil},
		{Plan{UseClass: "consumer", Sources: []string{""}}, AudiencePublic, nil},
		{Plan{UseClass: "consumer", Sources: []string{"ab"}}, AudienceOwn, nil},
		{Plan{UseClass: "consumer", Sources: []string{"ab"}}, AudiencePublic, []string{"t1"}},
		{Plan{UseClass: "consumer", Sources: []string{"ab"}}, AudiencePublic, []string{"t3"}},
		{Plan{UseClass: "consumer", Sources: []string{"ab"}}, AudiencePublic, []string{"t1", "t3"}},
	}
	seen := map[string]int{}
	for i, p := range profiles {
		k := profileKey(reg, p.plan, p.aud, p.accepted)
		if j, ok := seen[k]; ok {
			t.Errorf("profiles %d and %d share the key %q", j, i, k)
		}
		seen[k] = i
	}
	// Accepting terms the register does not ask to be accepted, or does
	// not hold, names no other profile.
	plain := profileKey(reg, profiles[0].plan, AudiencePublic, nil)
	if k := profileKey(reg, profiles[0].plan, AudiencePublic, []string{"t2", "unheard-of"}); k != plain {
		t.Errorf("accepting terms that decide nothing made a new profile %q", k)
	}
}
