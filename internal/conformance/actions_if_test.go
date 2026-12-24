package conformance_test

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// ifToken splits an Actions if: expression into its tokens.
var ifToken = regexp.MustCompile(`'[^']*'|==|!=|&&|\|\||!|\(|\)|[a-z]+\(\)|[A-Za-z_][\w.-]*|\S`)

// statusCall: an if: naming one of these is not wrapped in success() && (…).
var statusCall = regexp.MustCompile(`\b(?:always|cancelled|failure|success)\(\)`)

// evalIf evaluates an Actions job or step if: the way a runner decides it:
// `${{ }}` is optional; the names in ctx are the contexts (a name ctx lacks is
// an error, never a guess); string, true, false and null literals; the status
// functions (cancelled() false, always() true, failure() false, success()
// true only while every needs.<id>.result in ctx is success); !, ==, !=, &&,
// || and parentheses, with Actions' precedence (! over == and !=, over &&,
// over ||). An if: without a status function is success() && (…). Values of
// different types compare as numbers (null, false and the empty string are 0,
// true is 1, a non-numeric string NaN), strings ignoring case; the empty
// string, 0, false and null are false.
func evalIf(expr string, ctx map[string]any) (bool, error) {
	expr = strings.TrimSpace(expr)
	if strings.HasPrefix(expr, "${{") && strings.HasSuffix(expr, "}}") {
		expr = strings.TrimSpace(expr[3 : len(expr)-2])
	}
	succeeded := true
	for k, v := range ctx {
		if strings.HasPrefix(k, "needs.") && strings.HasSuffix(k, ".result") && v != "success" {
			succeeded = false
		}
	}
	if expr == "" {
		return succeeded, nil
	}
	if !statusCall.MatchString(expr) && !succeeded {
		return false, nil
	}
	p := &ifParser{toks: ifToken.FindAllString(expr, -1), ctx: ctx, succeeded: succeeded}
	v, err := p.or()
	if err == nil && p.i != len(p.toks) {
		err = fmt.Errorf("trailing tokens in %q", expr)
	}
	if err != nil {
		return false, err
	}
	return truthy(v), nil
}

type ifParser struct {
	toks      []string
	i         int
	ctx       map[string]any
	succeeded bool
}

func (p *ifParser) peek() string {
	if p.i < len(p.toks) {
		return p.toks[p.i]
	}
	return ""
}

func (p *ifParser) or() (any, error) {
	v, err := p.and()
	for err == nil && p.peek() == "||" {
		p.i++
		var r any
		if r, err = p.and(); !truthy(v) {
			v = r
		}
	}
	return v, err
}

func (p *ifParser) and() (any, error) {
	v, err := p.cmp()
	for err == nil && p.peek() == "&&" {
		p.i++
		var r any
		if r, err = p.cmp(); truthy(v) {
			v = r
		}
	}
	return v, err
}

// unary: ! binds tighter than == and !=, as in Actions (!a == b is (!a) == b).
func (p *ifParser) unary() (any, error) {
	if p.peek() != "!" {
		return p.primary()
	}
	p.i++
	v, err := p.unary()
	return !truthy(v), err
}

func (p *ifParser) cmp() (any, error) {
	a, err := p.unary()
	op := p.peek()
	if err != nil || (op != "==" && op != "!=") {
		return a, err
	}
	p.i++
	b, err := p.unary()
	return looseEqual(a, b) == (op == "=="), err
}

func (p *ifParser) primary() (any, error) {
	t := p.peek()
	p.i++
	switch {
	case t == "(":
		v, err := p.or()
		if err == nil && p.peek() != ")" {
			err = fmt.Errorf("unbalanced ( at token %d", p.i)
		}
		p.i++
		return v, err
	case strings.HasPrefix(t, "'"):
		return t[1 : len(t)-1], nil
	case t == "true", t == "false":
		return t == "true", nil
	case t == "null":
		return nil, nil
	case t == "cancelled()", t == "failure()":
		return false, nil
	case t == "always()":
		return true, nil
	case t == "success()":
		return p.succeeded, nil
	}
	if v, ok := p.ctx[t]; ok {
		return v, nil
	}
	return nil, fmt.Errorf("unknown token %q", t)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	}
	return true
}

func asNumber(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		if strings.TrimSpace(x) == "" {
			return 0
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f
		}
	}
	return math.NaN()
}

func looseEqual(a, b any) bool {
	if sa, ok := a.(string); ok {
		if sb, ok := b.(string); ok {
			return strings.EqualFold(sa, sb)
		}
	}
	if ba, ok := a.(bool); ok {
		if bb, ok := b.(bool); ok {
			return ba == bb
		}
	}
	if a == nil && b == nil {
		return true
	}
	return asNumber(a) == asNumber(b)
}

// runs: whether a job (or step) with this if: runs in ctx; an expression the
// evaluator cannot read counts as not running, so a rule over it fails.
func runs(expr string, ctx map[string]any) bool {
	ok, err := evalIf(expr, ctx)
	return err == nil && ok
}

func TestEvalIfReadsActionsExpressions(t *testing.T) {
	for _, c := range []struct {
		expr string
		ctx  map[string]any
		want bool
	}{
		{"inputs.skip_snyk != true", map[string]any{"inputs.skip_snyk": nil}, true},
		{"inputs.skip_snyk != true", map[string]any{"inputs.skip_snyk": true}, false},
		{"inputs.skip_snyk == true", map[string]any{"inputs.skip_snyk": false}, false},
		{"vars.X == 'true'", map[string]any{"vars.X": ""}, false},
		{"vars.X == 'true'", map[string]any{"vars.X": "TRUE"}, true},
		{"inputs.ref == ''", map[string]any{"inputs.ref": nil}, true},
		{"${{ !cancelled() && needs.a.result == 'success' }}", map[string]any{"needs.a.result": "success", "needs.b.result": "skipped"}, true},
		{"needs.a.result == 'success'", map[string]any{"needs.a.result": "success", "needs.b.result": "skipped"}, false},
		{"", map[string]any{"needs.a.result": "failure"}, false},
		{"(vars.X == 'a' || vars.X == 'b') && !(vars.X == 'b')", map[string]any{"vars.X": "a"}, true},
		// ! binds tighter than ==: (!'a') == 'b' is false == 'b', false; !('a' == 'b') would be true
		{"!vars.X == 'b'", map[string]any{"vars.X": "a"}, false},
		{"!vars.X != 'b'", map[string]any{"vars.X": "a"}, true},
		{"vars.X == 'a' || vars.X == 'b' && false", map[string]any{"vars.X": "a"}, true},
	} {
		if got, err := evalIf(c.expr, c.ctx); err != nil || got != c.want {
			t.Errorf("evalIf(%q, %v) = %v, %v; want %v", c.expr, c.ctx, got, err, c.want)
		}
	}
	for _, bad := range []string{"unknown.name == 'x'", "(vars.X == 'a'", "vars.X === 'a'"} {
		if _, err := evalIf(bad, map[string]any{"vars.X": "a"}); err == nil {
			t.Errorf("evalIf(%q) read an expression it cannot", bad)
		}
	}
}
