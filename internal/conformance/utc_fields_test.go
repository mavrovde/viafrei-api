package conformance_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// utcCalls are the httpapi helpers that state an instant, or each of a
// list of instants, in UTC.
var utcCalls = []string{"utc", "utcOf", "utcOrNil", "utcEach"}

// utcFinding is one instant an answer states that may not be in UTC.
type utcFinding struct {
	pos, field, value string
}

func (f utcFinding) String() string { return f.pos + ": " + f.field + " = " + f.value }

// utcLint reads the Go files of one package and names every assignment of
// an answer's instant (an exported field of type time.Time, *time.Time or a
// slice of either, with a JSON name, of a struct of the package) whose value
// is not evidently in UTC: a call of a utcCalls helper, a call of .UTC(), nil,
// or a local variable every assignment of which is one of these (taken
// whole or by address). The store reads instants in the process's zone, so
// an instant passed on as read is stated in the zone of the machine that
// runs the API. A field whose struct the lint cannot tell is named too.
func utcLint(fs *token.FileSet, files []*ast.File) []utcFinding {
	fields := map[string]map[string]bool{} // struct → its instants
	other := map[string]bool{}             // names some struct holds as no instant
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, fl := range st.Fields.List {
				for _, nm := range fl.Names {
					if !isInstant(fl.Type) || !nm.IsExported() || !jsonNamed(fl.Tag) {
						other[nm.Name] = true
						continue
					}
					if fields[ts.Name.Name] == nil {
						fields[ts.Name.Name] = map[string]bool{}
					}
					fields[ts.Name.Name][nm.Name] = true
				}
			}
			return true
		})
	}
	instantIn := map[string][]string{} // field name → the structs holding it as an instant
	for s, fs := range fields {
		for f := range fs {
			instantIn[f] = append(instantIn[f], s)
		}
	}
	var out []utcFinding
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			l := &utcFunc{fs: fs, fields: fields, other: other, instantIn: instantIn, locals: localsOf(fn), types: localTypes(fn)}
			l.walk(fn.Body, "")
			out = append(out, l.found...)
		}
	}
	return out
}

// utcFunc lints one function.
type utcFunc struct {
	fs        *token.FileSet
	fields    map[string]map[string]bool
	other     map[string]bool
	instantIn map[string][]string
	locals    map[string][]ast.Expr // a local variable → every value assigned to it
	types     map[string]string     // a local variable → the struct it holds, when declared with one
	found     []utcFinding
}

// walk visits n; elem is the struct an untyped composite literal at n is.
func (l *utcFunc) walk(n ast.Node, elem string) {
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			l.literal(x, elem)
			return false
		case *ast.AssignStmt:
			if x.Tok != token.ASSIGN || len(x.Lhs) != len(x.Rhs) {
				return true
			}
			for i, lhs := range x.Lhs {
				se, ok := lhs.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				if !l.evident(x.Rhs[i], 0) && l.instant(l.structOf(se.X), se.Sel.Name, se.Pos()) {
					l.report(se.Pos(), se.Sel.Name, x.Rhs[i])
				}
			}
		}
		return true
	})
}

// literal lints a composite literal of the struct name (its own type when
// it states one, else elem) and the literals inside it.
func (l *utcFunc) literal(x *ast.CompositeLit, elem string) {
	name, inner := elem, ""
	switch t := x.Type.(type) {
	case *ast.Ident:
		name = t.Name
	case *ast.ArrayType:
		name, inner = "", typeName(t.Elt)
	case *ast.MapType:
		name, inner = "", typeName(t.Value)
	}
	for _, el := range x.Elts {
		v := el
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			v = kv.Value
			if k, ok := kv.Key.(*ast.Ident); ok && name != "" && l.fields[name][k.Name] && !l.evident(v, 0) {
				l.report(kv.Pos(), name+"."+k.Name, v)
			}
		}
		if c, ok := v.(*ast.CompositeLit); ok && c.Type == nil {
			l.literal(c, inner)
			continue
		}
		l.walk(v, inner)
	}
}

// instant reports whether the field name of the struct s is an answer's
// instant; when s is unknown, whether the name is one in every struct that
// holds it. A name that is an instant in one struct and something else in
// another, of a struct the lint cannot tell, is named for a reader.
func (l *utcFunc) instant(s, name string, pos token.Pos) bool {
	if s != "" {
		if _, known := l.fields[s]; known || !l.other[name] {
			return l.fields[s][name]
		}
		return false
	}
	if len(l.instantIn[name]) == 0 {
		return false
	}
	if l.other[name] {
		l.found = append(l.found, utcFinding{pos: l.fs.Position(pos).String(), field: "?." + name, value: "(the struct cannot be told; declare the variable with its type)"})
		return false
	}
	return true
}

// structOf is the struct the expression e holds, when the function states it.
func (l *utcFunc) structOf(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return l.types[x.Name]
	case *ast.IndexExpr:
		return l.structOf(x.X)
	case *ast.ParenExpr:
		return l.structOf(x.X)
	case *ast.StarExpr:
		return l.structOf(x.X)
	}
	return ""
}

// evident reports whether e is evidently an instant in UTC.
func (l *utcFunc) evident(e ast.Expr, depth int) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return l.evident(x.X, depth)
	case *ast.UnaryExpr:
		return x.Op == token.AND && l.evident(x.X, depth)
	case *ast.Ident:
		if x.Name == "nil" {
			return true
		}
		vs := l.locals[x.Name]
		if len(vs) == 0 || depth > 4 {
			return false
		}
		for _, v := range vs {
			if !l.evident(v, depth+1) {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		switch f := x.Fun.(type) {
		case *ast.Ident:
			return slices.Contains(utcCalls, f.Name)
		case *ast.SelectorExpr:
			if f.Sel.Name == "UTC" {
				return true
			}
			// x.UTC().Truncate(d) and the like keep the zone.
			if inner, ok := f.X.(*ast.CallExpr); ok && slices.Contains([]string{"Truncate", "Round", "Add"}, f.Sel.Name) {
				return l.evident(inner, depth)
			}
		}
	}
	return false
}

func (l *utcFunc) report(pos token.Pos, field string, v ast.Expr) {
	l.found = append(l.found, utcFinding{pos: l.fs.Position(pos).String(), field: field, value: exprText(v)})
}

// localsOf maps each variable the function assigns to every value it is
// given (by :=, = or var).
func localsOf(fn *ast.FuncDecl) map[string][]ast.Expr {
	out := map[string][]ast.Expr{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) != len(x.Rhs) {
				return true
			}
			for i, lhs := range x.Lhs {
				if id, ok := lhs.(*ast.Ident); ok {
					out[id.Name] = append(out[id.Name], x.Rhs[i])
				}
			}
		case *ast.ValueSpec:
			for i, id := range x.Names {
				if i < len(x.Values) {
					out[id.Name] = append(out[id.Name], x.Values[i])
				}
			}
		}
		return true
	})
	return out
}

// localTypes maps each parameter, result and local variable the function
// declares with a struct type, or builds from a literal of one, to it.
func localTypes(fn *ast.FuncDecl) map[string]string {
	out := map[string]string{}
	for _, fl := range []*ast.FieldList{fn.Recv, fn.Type.Params, fn.Type.Results} {
		if fl == nil {
			continue
		}
		for _, f := range fl.List {
			for _, nm := range f.Names {
				out[nm.Name] = typeName(f.Type)
			}
		}
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ValueSpec:
			for _, id := range x.Names {
				if x.Type != nil {
					out[id.Name] = typeName(x.Type)
				}
			}
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE || len(x.Lhs) != len(x.Rhs) {
				return true
			}
			for i, lhs := range x.Lhs {
				id, ok := lhs.(*ast.Ident)
				if !ok {
					continue
				}
				r := x.Rhs[i]
				if u, ok := r.(*ast.UnaryExpr); ok && u.Op == token.AND {
					r = u.X
				}
				if c, ok := r.(*ast.CompositeLit); ok {
					out[id.Name] = typeName(c.Type)
				}
			}
		}
		return true
	})
	return out
}

// typeName is the struct a type expression names (through pointers and
// slices), "" for any other.
func typeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.ArrayType:
		return typeName(t.Elt)
	case *ast.SelectorExpr:
		// Another package's struct holds no answer of this one.
		if p, ok := t.X.(*ast.Ident); ok {
			return p.Name + "." + t.Sel.Name
		}
	}
	return ""
}

// isInstant reports whether the type is time.Time, *time.Time or a slice
// of either.
func isInstant(e ast.Expr) bool {
	switch t := e.(type) {
	case *ast.StarExpr:
		return isInstant(t.X)
	case *ast.ArrayType:
		return isInstant(t.Elt)
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && id.Name == "time" && t.Sel.Name == "Time"
	}
	return false
}

// jsonNamed reports whether the tag gives the field a JSON name.
func jsonNamed(tag *ast.BasicLit) bool {
	if tag == nil {
		return false
	}
	s, err := strconv.Unquote(tag.Value)
	if err != nil {
		return false
	}
	name, ok := reflect.StructTag(s).Lookup("json")
	return ok && name != "-" && !strings.HasPrefix(name, "-,")
}

func exprText(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.SelectorExpr:
		return exprText(x.X) + "." + x.Sel.Name
	case *ast.Ident:
		return x.Name
	case *ast.UnaryExpr:
		return x.Op.String() + exprText(x.X)
	case *ast.CallExpr:
		return exprText(x.Fun) + "(…)"
	case *ast.IndexExpr:
		return exprText(x.X) + "[…]"
	}
	return fmt.Sprintf("%T", e)
}

func parseDir(t *testing.T, fs *token.FileSet, dir string) []*ast.File {
	t.Helper()
	var out []*ast.File
	for _, p := range goFiles(t, dir) {
		if filepath.Dir(p) != filepath.Join(root, dir) {
			continue
		}
		f, err := parser.ParseFile(fs, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	return out
}

// TestEveryInstantAnAnswerStatesIsInUTC: every instant the HTTP adapter
// puts in an answer is stated in UTC, whatever zone the process runs in
// (the plans example drifted on a runner in UTC from the answer recorded
// in Europe/Berlin).
func TestEveryInstantAnAnswerStatesIsInUTC(t *testing.T) {
	fs := token.NewFileSet()
	files := parseDir(t, fs, filepath.Join("internal", "adapters", "httpapi"))
	if len(files) < 50 {
		t.Fatalf("only %d files of the HTTP adapter read", len(files))
	}
	for _, f := range utcLint(fs, files) {
		t.Errorf("%s: an instant of an answer not evidently in UTC; state it with utc(…) or .UTC()", f)
	}
}

// TestTheUTCLintCanSayNo: the planted instants passed on as read are named,
// each way an answer can be built; the ones stated in UTC are not.
func TestTheUTCLintCanSayNo(t *testing.T) {
	const src = `package p

import "time"

type Answer struct {
	At     time.Time    ` + "`json:\"at\"`" + `
	Since  *time.Time   ` + "`json:\"since\"`" + `
	Starts []*time.Time ` + "`json:\"starts\"`" + `
	From   *time.Time   ` + "`json:\"from\"`" + `
	kept   time.Time
	Hidden time.Time    ` + "`json:\"-\"`" + `
}

type Other struct {
	From *string ` + "`json:\"from\"`" + `
}

func build(read time.Time, p *time.Time, ps []*time.Time) (Answer, []Answer, Other) {
	t := read.UTC()
	var u *time.Time
	u = p
	a := Answer{At: read, Since: p, Starts: ps, kept: read, Hidden: read}
	list := []Answer{{At: read}, {At: read.UTC(), Since: utc(p), Starts: utcEach(ps)}}
	good := Answer{At: read.UTC().Truncate(time.Second), Since: &t, From: nil}
	good.Since = utc(p)
	a.From = p
	a.Since = u
	var b Answer
	b.At = read
	o := Other{}
	o.From = nil
	return a, append(list, good, b), o
}

func unknown(x interface{ Get() *Answer }, p *time.Time, read time.Time) {
	x.Get().From = p
	x.Get().Since = utc(p)
	q := other.Query{}
	q.From = read
}
`
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "planted.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range utcLint(fs, []*ast.File{f}) {
		got = append(got, x.field+" = "+x.value)
	}
	want := []string{"Answer.At = read", "Answer.Since = p", "Answer.Starts = ps", "Answer.At = read", "From = p", "Since = u", "At = read",
		"?.From = (the struct cannot be told; declare the variable with its type)"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the lint named\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
