// Package differential compares the module with other implementations: what it reads with
// go-abnf and with the parser of Mangle, and what it concludes with other engines.
package differential

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"codeberg.org/TauCeti/mangle-go/analysis"
	"codeberg.org/TauCeti/mangle-go/ast"
	"codeberg.org/TauCeti/mangle-go/engine"
	"codeberg.org/TauCeti/mangle-go/factstore"
	"codeberg.org/TauCeti/mangle-go/parse"

	datalog "github.com/rhizophora/go-dbsp-datalog"
	"github.com/rhizophora/go-dbsp-datalog/internal/oracle"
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
	case datalog.SymbolKind:
		return datalog.Number(100)
	case datalog.StringKind:
		return datalog.Number(200)
	}
	return v
}

var (
	symbol = regexp.MustCompile(`\bn\b`)
	text   = regexp.MustCompile(`"s"`)
)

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
		if t.Variable == "" && t.Reducer == "" {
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
		c.Computes = c.Computes || r.Groups()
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
		c.Conclusions = append(c.Conclusions, text.ReplaceAllString(symbol.ReplaceAllString(f, "100"), "200"))
	}
	slices.Sort(c.Conclusions)
	if c.Computes && !numeric { // a name has no sum here, and would have one as a number
		return nil, nil
	}

	var written strings.Builder
	for _, r := range c.Program.Rules {
		written.WriteString(toMangle(r) + "\n")
	}
	unit, err := parse.Unit(strings.NewReader(written.String()))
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
// says for which of the other arguments there is a value.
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
		n.Rules = append(n.Rules, r)
	}
	return n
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
		grouped[name] = grouped[name] || r.Groups()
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
		text.WriteString(toMangle(r) + "\n")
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
