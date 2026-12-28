package differential

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"codeberg.org/TauCeti/mangle-go/analysis"
	"codeberg.org/TauCeti/mangle-go/ast"
	"codeberg.org/TauCeti/mangle-go/engine"
	"codeberg.org/TauCeti/mangle-go/factstore"
	"codeberg.org/TauCeti/mangle-go/parse"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
	"github.com/cvewatcher/go-dbsp-datalog/internal/oracle"
)

// Case is a program that the engine of this module has run, by changes. Its values are
// integers, in the order of those that were drawn: other engines have types.
type Case struct {
	Program     datalog.Program
	Facts       []datalog.Fact // at the end
	Conclusions []string       // for these facts, in order
	Stratified  bool           // what most engines ask for
	Computes    bool           // has operations, or groups
	Divides     bool           // maybe by 0, which other engines do not take
}

func number(v datalog.Value) datalog.Value {
	switch v.Kind() {
	case datalog.NameKind:
		return datalog.Number(100)
	case datalog.StringKind:
		return datalog.Number(200)
	}
	return v
}

var numbers = strings.NewReplacer("/n", "100", `"s"`, "200")

// Draw runs a program made from bytes, and gives nothing when it has no meaning.
func Draw(data []byte) (*Case, error) {
	seen, err := oracle.Engine(data)
	if err != nil || seen.Refused {
		return nil, err
	}
	c := &Case{Program: datalog.Program{Inputs: seen.Program.Inputs}}
	numeric := true
	see := func(v datalog.Value) { numeric = numeric && v.Kind() == datalog.NumberKind }
	term := func(t datalog.Term) datalog.Term {
		if t.Variable == "" {
			see(t.Constant)
			return datalog.Const(number(t.Constant))
		}
		return t
	}
	atoms := func(all ...datalog.Atom) (n []datalog.Atom) {
		for _, a := range all {
			x := datalog.Atom{Predicate: a.Predicate}
			for _, t := range a.Args {
				x.Args = append(x.Args, term(t))
			}
			n = append(n, x)
		}
		return
	}
	for _, r := range seen.Program.Rules {
		n := datalog.Rule{Head: atoms(r.Head)[0], Body: atoms(r.Body...), Not: atoms(r.Not...)}
		for _, w := range r.Where {
			n.Where = append(n.Where, datalog.Condition{Left: term(w.Left), Op: w.Op, Right: term(w.Right)})
		}
		for _, l := range r.Let {
			c.Computes = true
			c.Divides = c.Divides || (l.Op == datalog.Quotient || l.Op == datalog.Remainder) &&
				(l.Right.Variable != "" || l.Right.Constant.Number() == 0)
			n.Let = append(n.Let, datalog.Let{Result: term(l.Result), Op: l.Op, Left: term(l.Left), Right: term(l.Right)})
		}
		if a := r.Aggregate; a != nil {
			c.Computes = true
			n.Aggregate = &datalog.Aggregate{By: a.By}
			for _, x := range a.Results {
				x.Of = term(x.Of)
				n.Aggregate.Results = append(n.Aggregate.Results, x)
			}
		}
		c.Program.Rules = append(c.Program.Rules, n)
	}
	for _, f := range seen.Facts {
		n := datalog.Fact{Predicate: f.Predicate}
		for _, v := range f.Args {
			see(v)
			n.Args = append(n.Args, number(v))
		}
		c.Facts = append(c.Facts, n)
	}
	for _, f := range seen.Conclusions {
		c.Conclusions = append(c.Conclusions, numbers.Replace(f))
	}
	slices.Sort(c.Conclusions)
	if c.Computes && !numeric { // a name has no sum here, and would have one as a number
		return nil, nil
	}

	unit, err := parse.Unit(strings.NewReader(oracle.Text(c.Program)))
	if err != nil {
		return nil, err
	}
	p := analysis.Program{IdbPredicates: map[ast.PredicateSym]struct{}{}, Rules: unit.Clauses}
	for _, r := range unit.Clauses {
		p.IdbPredicates[r.Head.Predicate] = struct{}{}
	}
	_, _, err = analysis.Stratify(p)
	c.Stratified = err == nil
	return c, nil
}

func (c *Case) String() string {
	return fmt.Sprintf("%s%v\nconclusions: %v", oracle.Text(c.Program), c.Facts, c.Conclusions)
}

// named gives the program without _ in negated atoms, that Mangle refuses: a predicate
// says for which of the other arguments there is a value. It also names the constants that
// a group reads, for which the engine of Mangle panics.
func named(p datalog.Program) datalog.Program {
	n := datalog.Program{Inputs: p.Inputs}
	for i, r := range p.Rules {
		r.Not = slices.Clone(r.Not)
		for j, a := range r.Not {
			if !slices.Contains(a.Args, datalog.Var(datalog.Any)) {
				continue
			}
			some := datalog.Atom{Predicate: fmt.Sprintf("some%d_%d", i, j)}
			body := datalog.Atom{Predicate: a.Predicate}
			not := datalog.Atom{Predicate: some.Predicate}
			for k, t := range a.Args {
				if t.Variable == datalog.Any {
					body.Args = append(body.Args, t)
					continue
				}
				v := datalog.Var(fmt.Sprint("X", k))
				some.Args, body.Args, not.Args = append(some.Args, v), append(body.Args, v), append(not.Args, t)
			}
			r.Not[j] = not
			n.Rules = append(n.Rules, datalog.Rule{Head: some, Body: []datalog.Atom{body}})
		}
		if r.Aggregate != nil {
			a := datalog.Aggregate{By: r.Aggregate.By}
			for j, x := range r.Aggregate.Results {
				if x.Op != datalog.Count && x.Of.Variable == "" {
					v := datalog.Var(fmt.Sprint("X", j))
					r.Where = append(slices.Clone(r.Where), datalog.Condition{Left: v, Op: datalog.Equal, Right: x.Of})
					x.Of = v
				}
				a.Results = append(a.Results, x)
			}
			r.Aggregate = &a
		}
		n.Rules = append(n.Rules, r)
	}
	return n
}

// ordered writes a rule with what gives a value before what reads it, as Mangle asks.
func ordered(r datalog.Rule) string {
	known := map[string]bool{"": true}
	where, let := slices.Clone(r.Where), slices.Clone(r.Let)
	r.Where, r.Let = nil, nil
	var parts []string
	for _, a := range r.Body {
		parts = append(parts, a.String())
		for _, t := range a.Args {
			known[t.Variable] = true
		}
	}
	for range len(where) + len(let) {
		where = slices.DeleteFunc(where, func(w datalog.Condition) bool {
			if w.Op != datalog.Equal || !known[w.Left.Variable] && !known[w.Right.Variable] {
				return false
			}
			known[w.Left.Variable], known[w.Right.Variable] = true, true
			parts = append(parts, w.String())
			return true
		})
		let = slices.DeleteFunc(let, func(l datalog.Let) bool {
			if !known[l.Left.Variable] || !known[l.Right.Variable] {
				return false
			}
			known[l.Result.Variable] = true
			parts = append(parts, l.String())
			return true
		})
	}
	for _, a := range r.Not {
		parts = append(parts, "!"+a.String())
	}
	for _, w := range where {
		parts = append(parts, w.String())
	}
	if parts == nil {
		return r.String()
	}
	transform := strings.TrimPrefix(datalog.Rule{Head: r.Head, Aggregate: r.Aggregate}.String(), r.Head.String())
	return r.Head.String() + " :- " + strings.Join(parts, ", ") + transform
}

// grownFromGroup tells whether a predicate gets facts from a group, and reads itself. The
// engine of Mangle does not follow what the group gave: with count(N) = 2, the rule
// p(M) :- p(N), M = fn:plus(N, 1) gives nothing. Soufflé and clingo do, as here.
func grownFromGroup(p datalog.Program) bool {
	grouped, reads := map[string]bool{}, map[string]map[string]bool{}
	for _, r := range p.Rules {
		name := r.Head.Predicate
		if reads[name] == nil {
			reads[name] = map[string]bool{}
		}
		grouped[name] = grouped[name] || r.Aggregate != nil
		for _, a := range r.Body {
			reads[name][a.Predicate] = true
		}
	}
	for range p.Rules { // through others
		for _, all := range reads {
			for x := range maps.Clone(all) {
				maps.Copy(all, reads[x])
			}
		}
	}
	for name := range grouped {
		if grouped[name] && reads[name][name] {
			return true
		}
	}
	return false
}

// Compare runs a program made from bytes, then gives it to the engine of Mangle. It tells
// whether Mangle takes such a program.
func Compare(data []byte) (bool, error) {
	c, err := Draw(data)
	if err != nil || c == nil || !c.Stratified || c.Divides || grownFromGroup(c.Program) {
		return false, err
	}
	got, err := c.Mangle()
	if err != nil && strings.Contains(err.Error(), "must be a distinct variable") { // two names of a value
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w\n%v", err, c)
	}
	if !slices.Equal(got, c.Conclusions) {
		return false, fmt.Errorf("%v\nMangle: %v", c, got)
	}
	return true, nil
}

// Mangle gives the conclusions of the engine of Mangle, which starts from scratch.
func (c *Case) Mangle() ([]string, error) {
	var text strings.Builder
	for _, in := range c.Program.Inputs {
		fmt.Fprintf(&text, "Decl %s(%s).\n", in.Predicate, []string{"X", "X, Y", "X, Y, Z"}[in.Arity-1])
	}
	for _, f := range c.Facts {
		fmt.Fprintf(&text, "%v.\n", f)
	}
	for _, r := range named(c.Program).Rules {
		text.WriteString(ordered(r) + "\n")
	}
	unit, err := parse.Unit(strings.NewReader(text.String()))
	if err != nil {
		return nil, err
	}
	p, err := analysis.AnalyzeOneUnit(unit, nil)
	if err != nil {
		return nil, err
	}
	store := factstore.NewSimpleInMemoryStore()
	if err := engine.EvalProgram(p, store); err != nil {
		return nil, err
	}
	all := []string{}
	for _, p := range store.ListPredicates() {
		if !strings.HasPrefix(p.Symbol, "d") || strings.HasSuffix(p.Symbol, ast.InternalPredicateSuffix) {
			continue
		}
		err := store.GetFacts(ast.NewQuery(p), func(a ast.Atom) error {
			all = append(all, strings.ReplaceAll(a.String(), ",", ", "))
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(all)
	return slices.Compact(all), nil
}
