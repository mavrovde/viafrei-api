package conformance_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// sourceNamesFile are the only names of sources the product code may hold,
// each with its reason: name, tab, reason. They are registers whose own keys
// the code joins or prints, never a source of messages, places or prices.
const sourceNamesFile = "test/scope/source_names.tsv"

var (
	// familyValue is the name of a constant or a list that holds sources.
	familyValue = regexp.MustCompile(`(^|[a-z])(Family|Families)$|^(family|families)$`)
	// sourceTest is a statement's test of a row's source against a name, in
	// whatever form a new source's name takes.
	sourceTest = regexp.MustCompile(`(?i)\b(?:source_feed|source_id|source_ref|feed_key|source_family)\b\s*(?:=|<>|!=|(?:not\s+)?in\s*\()\s*'([^'\s]+)'`)
)

// noNamePart tells a character that is no part of a name or of a path of names.
func noNamePart(r rune) bool {
	return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' && r != '.'
}

// sourceNamesIn are the names of sources text holds: a word that is one of
// names, or what a statement compares a row's source with.
func sourceNamesIn(text string, names map[string]bool) []string {
	var out []string
	for w := range strings.FieldsFuncSeq(text, noNamePart) {
		// A part of a longer name (a table, a column's path, a file) is none.
		if w, _, _ = strings.Cut(w, "."); names[w] {
			out = append(out, w)
		}
	}
	// The data files are megabytes of words and no statement.
	if low := strings.ToLower(text); strings.Contains(low, "source_") || strings.Contains(low, "feed_key") {
		for _, m := range sourceTest.FindAllStringSubmatch(text, -1) {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// productTexts are the texts of a product file: the string literals of a Go
// file, its struct tags among them, or a data file whole.
func productTexts(t *testing.T, path string) []string {
	t.Helper()
	if !strings.HasSuffix(path, ".go") {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return []string{string(b)}
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if _, ok := n.(*ast.ImportSpec); ok {
			return false
		}
		if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, err := strconv.Unquote(l.Value)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			out = append(out, s)
		}
		// What a value called a family holds is read as a statement's test.
		if v, ok := n.(*ast.ValueSpec); ok && len(v.Names) == 1 && familyValue.MatchString(v.Names[0].Name) {
			for _, x := range v.Values {
				list := []ast.Expr{x}
				if c, ok := x.(*ast.CompositeLit); ok {
					list = c.Elts
				}
				for _, e := range list {
					if l, ok := e.(*ast.BasicLit); ok && l.Kind == token.STRING && !strings.Contains(l.Value, "'") {
						out = append(out, "source_feed = '"+strings.Trim(l.Value, "\"`")+"'")
					}
				}
			}
		}
		return true
	})
	return out
}

// TestNoProductCodeNamesASource: which source answers what is what the
// database states of it, so a new source needs no release. No text of the
// product code, its statements, documentation and data files names one; the
// exceptions are listed with their reason, and one no longer used fails.
func TestNoProductCodeNamesASource(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, sourceNamesFile))
	if err != nil {
		t.Fatal(err)
	}
	allowed, used := map[string]bool{}, map[string]bool{}
	for i, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(l, "#") {
			continue
		}
		name, reason, ok := strings.Cut(l, "\t")
		if !ok || strings.TrimSpace(reason) == "" || allowed[name] {
			t.Fatalf("%s:%d: not a name of its own with a reason", sourceNamesFile, i+1)
		}
		allowed[name] = true
	}
	names := map[string]bool{}
	for _, r := range answerseed.Registered() {
		// A one-word name is a word of the language too; a statement's test
		// finds it (sourceTest).
		if strings.ContainsAny(r.Source, "_-") {
			names[r.Source] = true
		}
	}
	for n := range allowed {
		names[n] = true
	}
	files := 0
	walk := func(t *testing.T, dir string) {
		if err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if slices.Contains([]string{"testdata", "testkit", "fixtures", "conformance"}, d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(path, "_test.go") || !slices.Contains([]string{".go", ".json", ".sql", ".tsv"}, filepath.Ext(path)) {
				return nil
			}
			files++
			for _, text := range productTexts(t, path) {
				for _, n := range sourceNamesIn(text, names) {
					used[n] = true
					if !allowed[n] {
						rel, _ := filepath.Rel(root, path)
						t.Errorf("%s names the source %s: ask the database (internal/domain/answers), or state in %s why this register is an exception", rel, n, sourceNamesFile)
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Each part of the code its own test; a part added is found here.
	parts := []string{"cmd"}
	for _, up := range []string{"internal", "internal/adapters"} {
		entries, err := os.ReadDir(filepath.Join(root, up))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if part := up + "/" + e.Name(); part != "internal/adapters" {
				parts = append(parts, part)
			}
		}
	}
	for _, part := range parts {
		t.Run(part, func(t *testing.T) { walk(t, part) })
	}
	if files < 200 || len(names) < 200 {
		t.Fatalf("only %d files read for %d names", files, len(names))
	}
	for n := range allowed {
		if !used[n] {
			t.Errorf("%s allows %s, which no product code names", sourceNamesFile, n)
		}
	}
}

// TestASourceNameIsFound: the forms a name takes in code, and what is none.
func TestASourceNameIsFound(t *testing.T) {
	names := map[string]bool{"city_works": true, "city-works": true, "operator": true}
	for text, want := range map[string]string{
		"city_works":                              "city_works",
		"where e.source_feed = 'new'":             "new",
		"where source_id not in ('other', 'x')":   "other",
		"w.feed_key='city-works'":                 "city-works",
		"select 1 from city_works_live":           "",
		"domains.city_works.id my_city_works":     "",
		"example:\"city_works\" doc:\"operator\"": "city_works operator",
		"where source_feed = $1":                  "",
		"city_works. Next, x.city_works":          "city_works",
		"city_works.id":                           "city_works",
		"Xcity_works 1city_works city_worksX":     "",
		"where SOURCE_REF <> 'new'":               "new",
	} {
		if got := strings.Join(sourceNamesIn(text, names), " "); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}
