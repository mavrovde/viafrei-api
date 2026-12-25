package main

import (
	"errors"
	"fmt"
	"go/constant"
	"regexp"
	"strings"

	"golang.org/x/tools/go/callgraph/cha"
	"golang.org/x/tools/go/callgraph/vta"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// program is the service's code as its calls: what each function calls, and
// what each package variable of the module begins with.
type program struct {
	module string
	all    map[*ssa.Function]bool
	// implementations are, for a call of an interface's method, every
	// function it may run; values the same for a call of a function value.
	implementations, values map[ssa.CallInstruction][]*ssa.Function
	begins                  map[*ssa.Global]*beginning
}

// beginning is a package variable's initial value: the strings it holds, the
// functions it names or calls and the variables it reads.
type beginning struct {
	strings map[string]bool
	funcs   []*ssa.Function
	vars    []*ssa.Global
}

// load reads the packages of the module in dir and everything they import.
func load(dir string, patterns ...string) (*program, error) {
	pkgs, err := packages.Load(&packages.Config{Mode: packages.LoadAllSyntax | packages.NeedModule, Dir: dir}, patterns...)
	if err != nil {
		return nil, err
	}
	var broken []error
	packages.Visit(pkgs, nil, func(p *packages.Package) {
		for _, e := range p.Errors {
			broken = append(broken, e)
		}
	})
	if len(broken) > 0 {
		return nil, errors.Join(broken...)
	}
	prog, _ := ssautil.AllPackages(pkgs, ssa.InstantiateGenerics)
	prog.Build()
	p := &program{
		module: pkgs[0].Module.Path, all: ssautil.AllFunctions(prog), begins: map[*ssa.Global]*beginning{},
		implementations: map[ssa.CallInstruction][]*ssa.Function{}, values: map[ssa.CallInstruction][]*ssa.Function{},
	}
	every := cha.CallGraph(prog)
	for _, n := range every.Nodes {
		for _, e := range n.Out {
			p.implementations[e.Site] = append(p.implementations[e.Site], e.Callee.Func)
		}
	}
	for _, n := range vta.CallGraph(p.all, every).Nodes {
		for _, e := range n.Out {
			p.values[e.Site] = append(p.values[e.Site], e.Callee.Func)
		}
	}
	for _, q := range prog.AllPackages() {
		if p.own(q) {
			p.begin(q.Func("init"))
		}
	}
	return p, nil
}

func (p *program) own(q *ssa.Package) bool {
	return q != nil && (q.Pkg.Path() == p.module || strings.HasPrefix(q.Pkg.Path(), p.module+"/"))
}

// inModule reports whether f is the module's own, an instance of its generic
// functions included.
func (p *program) inModule(f *ssa.Function) bool {
	return p.own(f.Pkg) || f.Origin() != nil && p.own(f.Origin().Pkg)
}

// begin notes what a package's init stores into its variables.
func (p *program) begin(init *ssa.Function) {
	for _, b := range init.Blocks {
		for _, ins := range b.Instrs {
			st, ok := ins.(*ssa.Store)
			if !ok {
				continue
			}
			g := global(st.Addr)
			if g == nil {
				continue
			}
			if p.begins[g] == nil {
				p.begins[g] = &beginning{strings: map[string]bool{}}
			}
			p.begins[g].walk(g, st.Val, map[ssa.Value]bool{})
		}
	}
}

// global is the package variable an address is of or in; nil for none.
func global(v ssa.Value) *ssa.Global {
	for {
		switch x := v.(type) {
		case *ssa.Global:
			return x
		case *ssa.IndexAddr:
			v = x.X
		case *ssa.FieldAddr:
			v = x.X
		default:
			return nil
		}
	}
}

// walk notes everything the value v of the variable g is made of.
func (b *beginning) walk(g *ssa.Global, v ssa.Value, seen map[ssa.Value]bool) {
	if v == nil || seen[v] {
		return
	}
	seen[v] = true
	switch x := v.(type) {
	case *ssa.Const:
		note(b.strings, x)
	case *ssa.Global:
		if x != g {
			b.vars = append(b.vars, x)
		}
	case *ssa.Function:
		b.funcs = append(b.funcs, x)
	case *ssa.Alloc, *ssa.MakeMap, *ssa.MakeSlice, *ssa.IndexAddr, *ssa.FieldAddr, *ssa.Slice:
		// a composite built in place: what is stored into it, too
		for _, r := range *v.Referrers() {
			switch y := r.(type) {
			case *ssa.MapUpdate:
				b.walk(g, y.Key, seen)
				b.walk(g, y.Value, seen)
			case *ssa.Store:
				b.walk(g, y.Val, seen)
			case *ssa.IndexAddr:
				b.walk(g, y, seen)
			case *ssa.FieldAddr:
				b.walk(g, y, seen)
			case *ssa.Slice:
				b.walk(g, y, seen)
			}
		}
	}
	if ins, ok := v.(ssa.Instruction); ok {
		for _, op := range ins.Operands(nil) {
			b.walk(g, *op, seen)
		}
	}
}

func note(out map[string]bool, k *ssa.Const) {
	if k.Value != nil && k.Value.Kind() == constant.String {
		out[constant.StringVal(k.Value)] = true
	}
}

// function is the package-level function name of the module's package at path.
func (p *program) function(path, name string) (*ssa.Function, error) {
	for f := range p.all {
		if f.Pkg != nil && f.Pkg.Pkg.Path() == p.module+"/"+path && f.Name() == name && f.Parent() == nil && f.Signature.Recv() == nil {
			return f, nil
		}
	}
	return nil, fmt.Errorf("no function %s in %s", name, path)
}

// reach is which of the names the code behind root states: every function it
// can call (an interface's method is each of its implementations) or takes as
// a value, and every package variable those read. It is more than one request
// runs, never less.
func (p *program) reach(root *ssa.Function, names []string) map[string]bool {
	found := map[string]bool{}
	seen, read := map[*ssa.Function]bool{}, map[*ssa.Global]bool{}
	queue := []*ssa.Function{root}
	var variable func(g *ssa.Global)
	variable = func(g *ssa.Global) {
		b := p.begins[g]
		if read[g] || b == nil {
			return
		}
		read[g] = true
		match(names, b.strings, found)
		queue = append(queue, b.funcs...)
		for _, v := range b.vars {
			variable(v)
		}
	}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		if seen[f] || !p.inModule(f) {
			continue
		}
		seen[f] = true
		stated := map[string]bool{}
		queue = append(queue, f.AnonFuncs...)
		for _, b := range f.Blocks {
			for _, ins := range b.Instrs {
				if c, ok := ins.(ssa.CallInstruction); ok {
					if c.Common().IsInvoke() {
						queue = append(queue, p.implementations[c]...)
					} else {
						queue = append(queue, p.values[c]...)
					}
				}
				for _, op := range ins.Operands(nil) {
					switch v := (*op).(type) {
					case *ssa.Const:
						note(stated, v)
					case *ssa.Global:
						variable(v)
					case *ssa.Function:
						queue = append(queue, v)
					}
				}
			}
		}
		match(names, stated, found)
	}
	return found
}

var verb = regexp.MustCompile(`%[0-9]*[dsv]`)

// match notes the names the strings of one function or variable state: as
// they are, by a stem ("api_nearby_need_") or a format string, or as one of
// the strings put after another.
func match(names []string, stated, found map[string]bool) {
	for s := range stated {
		if !strings.HasPrefix(s, "api_") {
			continue
		}
		stem := strings.HasSuffix(s, "_") && len(s) >= len("api_xxxxx_")
		var form *regexp.Regexp
		if strings.Contains(s, "%") {
			form = regexp.MustCompile("^" + verb.ReplaceAllString(regexp.QuoteMeta(s), "[0-9A-Za-z_]+") + "$")
		}
		for _, n := range names {
			rest, begins := strings.CutPrefix(n, s)
			if begins && (rest == "" || stem || stated[rest]) || form != nil && form.MatchString(n) {
				found[n] = true
			}
		}
	}
}
