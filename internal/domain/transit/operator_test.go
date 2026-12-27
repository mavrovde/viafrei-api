package transit

import (
	"slices"
	"testing"
)

func TestWithoutOperator(t *testing.T) {
	for in, want := range map[string]string{
		"S Potsdam Hauptbahnhof": "Potsdam Hauptbahnhof", "s+u Alexanderplatz": "Alexanderplatz", " U Zoo ": "Zoo", "S  Ostkreuz": "Ostkreuz",
		"Sömmerda": "Sömmerda", "S": "S", "": "", "U 6": "U 6", "S 25 Teltow": "S 25 Teltow", "S Bahn Hamburg": "S Bahn Hamburg", "S Au": "S Au", "SU Zoo": "SU Zoo",
	} {
		if got := WithoutOperator(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestOperatorForms(t *testing.T) {
	forms, starts := OperatorForms([]string{"essen", ""})
	if !slices.Equal(forms, []string{"suessen", "sessen", "uessen"}) || !slices.Equal(starts, []string{"S+U ", "S ", "U "}) {
		t.Errorf("%q %q", forms, starts)
	}
	if forms, starts = OperatorForms(nil); forms == nil || starts == nil || len(forms)+len(starts) != 0 {
		t.Errorf("none: %q %q", forms, starts)
	}
}
