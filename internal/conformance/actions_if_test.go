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

// runsStep: whether a step with this if: runs in ctx, every step before it
// having passed (a step's implicit success() is about its own job's steps,
// not about needs).
func runsStep(expr string, ctx map[string]any) bool {
	if expr == "" {
		return true
	}
	return runs("always() && ("+strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(expr), "${{"), "}}")+")", ctx)
}

// The ways a release run starts: a tag push (no inputs), release-please.yml's
// dispatch (skip_snyk false by default) and a maintainer's skip_snyk dispatch.
var skipInputs = []any{nil, false, true}

// The SNYK_DISABLED values: unset (”), on, and anything else (off).
var snykSwitch = []string{"", "true", "false"}

// snykSwitchFindings evaluates the SNYK_DISABLED switch over every start, switch
// value and Snyk result: release.yml's snyk job runs exactly while neither the
// input nor the switch skips it; publish runs past a passed Snyk, or a skipped
// one while the input or the switch is on, never past a failed or cancelled
// one; verify follows a publish a skipped Snyk let through; the run and the
// release page say so; snyk.yml's own runs skip the scan and say so while a
// call always scans.
func snykSwitchFindings(rel, sn snykWorkflow) []string {
	var out []string
	for _, in := range skipInputs {
		for _, sw := range snykSwitch {
			base := map[string]any{"inputs.skip_snyk": in, "vars.SNYK_DISABLED": sw}
			at := fmt.Sprintf("skip_snyk=%v and SNYK_DISABLED='%s'", in, sw)
			skip := in == true || sw == "true"
			if got := runs(rel.Jobs["snyk"].If, map[string]any{"inputs.skip_snyk": in, "vars.SNYK_DISABLED": sw, "needs.commit.result": "success"}); got == skip {
				out = append(out, fmt.Sprintf("release.yml's snyk job runs=%v with %s", got, at))
			}
			for _, res := range []string{"success", "failure", "cancelled", "skipped"} {
				ctx := map[string]any{"needs.commit.result": "success", "needs.mutation.result": "success", "needs.snyk.result": res}
				for k, v := range base {
					ctx[k] = v
				}
				want := res == "success" || (skip && res == "skipped")
				if got := runs(rel.Jobs["publish"].If, ctx); got != want {
					if want {
						out = append(out, fmt.Sprintf("publish does not run on a %s Snyk with %s", res, at))
					} else {
						out = append(out, fmt.Sprintf("publish accepts a %s Snyk with %s", res, at))
					}
				}
				// In a publish that runs, the switch's warning shows exactly when the switch (not the input) skipped Snyk.
				if !want || in == true {
					continue
				}
				warn, ok := stepRun(rel.Jobs["publish"], func(s snykStep) bool { return s.Name == snykSwitchWarning })
				if !ok || runsStep(warn.If, ctx) != (res == "skipped") || !strings.Contains(warn.Run, "::warning::") || !strings.Contains(warn.Run, "SNYK_DISABLED") {
					out = append(out, "publish does not warn when the SNYK_DISABLED switch skipped Snyk")
				}
			}
		}
	}
	after := map[string]any{"needs.publish.result": "success", "needs.snyk.result": "skipped"}
	if !runs(rel.Jobs["verify"].If, after) {
		out = append(out, "verify does not run after a publish that followed a skipped Snyk")
	}
	if runs(rel.Jobs["verify"].If, map[string]any{"needs.publish.result": "skipped", "needs.snyk.result": "skipped"}) {
		out = append(out, "verify runs without a publish")
	}
	page, ok := stepRun(rel.Jobs["publish"], func(s snykStep) bool { return s.Name == "Release page" })
	if !ok || page.Env["SNYK"] != "${{ needs.snyk.result }}" || page.Env["SKIP_SNYK"] != "${{ inputs.skip_snyk }}" ||
		!strings.Contains(page.Run, "if [[ $SNYK != success ]]; then") || !strings.Contains(page.Run, `why="the repository variable SNYK_DISABLED"`) ||
		!strings.Contains(page.Run, `echo "Snyk was skipped by $why: this release was published without a Snyk dependency scan."`) {
		out = append(out, "the release page does not say that Snyk was skipped, and by what")
	}
	off, hasOff := sn.Jobs["off"]
	for _, ref := range []any{nil, "0123456789abcdef0123456789abcdef01234567"} {
		for _, sw := range snykSwitch {
			ctx := map[string]any{"inputs.ref": ref, "vars.SNYK_DISABLED": sw}
			switched := ref == nil && sw == "true"
			if got := runs(sn.Jobs["snyk"].If, ctx); got == switched {
				out = append(out, fmt.Sprintf("snyk.yml's scan runs=%v with inputs.ref=%v and SNYK_DISABLED='%s'", got, ref, sw))
			}
			if !hasOff || runs(off.If, ctx) != switched {
				out = append(out, "snyk.yml does not say in its run that the switch skipped the scan")
			}
		}
	}
	if hasOff && (len(off.Steps) == 0 || !strings.Contains(off.Steps[0].Run, `echo "::warning::Snyk was skipped by the repository variable SNYK_DISABLED;`)) {
		out = append(out, "snyk.yml does not say in its run that the switch skipped the scan")
	}
	return dedupe(out)
}

func dedupe(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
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
