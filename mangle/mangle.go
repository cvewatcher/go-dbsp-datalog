// Package mangle reads programs in the syntax of Mangle
// (https://codeberg.org/TauCeti/mangle-go), of which it takes the Datalog part.
//
//	Decl uses(Service, Library).
//	Decl vulnerable(Library, Vulnerability).
//	Decl answered(Service, Vulnerability).
//
//	exploitable(S, V) :- uses(S, L), vulnerable(L, V), !answered(S, V).
//
//	risk(S, N) :- exploitable(S, V) |> do fn:group_by(S), let N = fn:count().
//
// A declared predicate that no rule concludes is an input. Of the functions, integers have
// fn:plus, fn:minus, fn:mult, fn:div and fn:mod, with two arguments, and groups have
// fn:count, fn:sum, fn:min and fn:max. The rest of Mangle is refused.
package mangle

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"codeberg.org/TauCeti/mangle-go/ast"
	"codeberg.org/TauCeti/mangle-go/parse"
	"codeberg.org/TauCeti/mangle-go/symbols"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

// ErrSyntax is returned for a text that is not a program of this part of Mangle.
var ErrSyntax = errors.New("invalid syntax")

// Parse reads a program. Several texts make a single one, e.g. a pack of rules each.
// Whether the program has a meaning is for datalog.Compile to tell.
//
// The texts are those of people you trust: a parser can be made slow on purpose.
func Parse(texts ...io.Reader) (datalog.Program, error) {
	var p datalog.Program
	var faults []error
	declared := map[string]int{}
	var order []string
	for _, text := range texts {
		unit, err := parse.Unit(text)
		if err != nil {
			return p, fmt.Errorf("%w: %s", ErrSyntax, strings.TrimSpace(err.Error()))
		}
		for _, d := range unit.Decls {
			name, n := d.DeclaredAtom.Predicate.Symbol, d.DeclaredAtom.Predicate.Arity
			if err := declaration(d); err != nil {
				faults = append(faults, fmt.Errorf("%w: %w: %v", ErrSyntax, err, d.DeclaredAtom))
			}
			if name == "Package" && n == 0 {
				continue
			}
			if m, ok := declared[name]; !ok {
				declared[name], order = n, append(order, name)
			} else if m != n {
				faults = append(faults, fmt.Errorf("%w: %s is declared with %d and %d arguments", ErrSyntax, name, m, n))
			}
		}
		for _, c := range unit.Clauses {
			r, err := rule(c)
			if err != nil {
				faults = append(faults, fmt.Errorf("%w: %w: %v", ErrSyntax, err, c))
				continue
			}
			p.Rules = append(p.Rules, r)
		}
	}

	concluded := map[string]bool{}
	for _, r := range p.Rules {
		name, n := r.Head.Predicate, len(r.Head.Args)
		if m, ok := declared[name]; ok && m != n {
			faults = append(faults, fmt.Errorf("%w: %s is declared with %d arguments, and has %d", ErrSyntax, name, m, n))
		}
		concluded[name] = true
	}
	for _, name := range order {
		if !concluded[name] {
			p.Inputs = append(p.Inputs, datalog.Relation{Predicate: name, Arity: declared[name]})
		}
	}
	return p, errors.Join(faults...)
}

// Fact reads a single fact, e.g. uses(/billing, /log4j).
func Fact(text string) (datalog.Fact, error) {
	// As a program: the function of Mangle for an atom ignores what comes after it
	p, err := Parse(strings.NewReader(text + "\n."))
	if err != nil {
		return datalog.Fact{}, err
	}
	if len(p.Rules) != 1 || len(p.Inputs) > 0 || len(p.Rules[0].Body)+len(p.Rules[0].Not)+len(p.Rules[0].Where) > 0 {
		return datalog.Fact{}, fmt.Errorf("%w: not a fact: %s", ErrSyntax, text)
	}
	head := p.Rules[0].Head
	f := datalog.Fact{Predicate: head.Predicate}
	for _, t := range head.Args {
		if t.Variable != "" {
			return datalog.Fact{}, fmt.Errorf("%w: %s is a variable: %s", ErrSyntax, t.Variable, text)
		}
		f.Args = append(f.Args, t.Constant)
	}
	return f, nil
}

// What a description may hold without a change of meaning.
var descriptions = map[string]bool{"doc": true, "arg": true, "extensional": true}

func declaration(d ast.Decl) error {
	if d.DeclaredAtom.Predicate.Symbol == "Package" {
		for _, a := range d.Descr {
			if a.Predicate.Symbol == "name" && len(a.Args) == 1 && !a.Args[0].Equals(ast.String("")) {
				return errors.New("packages are not supported")
			}
		}
		return nil
	}
	if d.DeclaredAtom.Predicate.Symbol == "Use" {
		return errors.New("packages are not supported")
	}
	if len(d.Bounds) > 0 || d.Constraints != nil {
		return errors.New("bounds and constraints are not supported")
	}
	for _, a := range d.Descr {
		if !descriptions[a.Predicate.Symbol] {
			return fmt.Errorf("%s is not supported in a declaration", a.Predicate.Symbol)
		}
	}
	return nil
}

func rule(c ast.Clause) (r datalog.Rule, err error) {
	if c.HeadTime != nil {
		return r, errors.New("temporal facts are not supported")
	}
	if r.Head, err = atom(c.Head); err != nil {
		return r, err
	}
	for _, premise := range c.Premises {
		switch x := premise.(type) {
		case ast.Atom:
			if op, ok := comparisons[x.Predicate.Symbol]; ok && len(x.Args) == 2 {
				err = compare(&r, x.Args[0], op, x.Args[1])
				break
			}
			var a datalog.Atom
			a, err = atom(x)
			r.Body = append(r.Body, a)
		case ast.NegAtom:
			var a datalog.Atom
			a, err = atom(x.Atom)
			r.Not = append(r.Not, a)
		case ast.Eq:
			if f, ok := x.Right.(ast.ApplyFn); ok {
				err = let(&r, x.Left, f)
			} else if f, ok := x.Left.(ast.ApplyFn); ok {
				err = let(&r, x.Right, f)
			} else {
				err = compare(&r, x.Left, datalog.Equal, x.Right)
			}
		case ast.Ineq:
			err = compare(&r, x.Left, datalog.Different, x.Right)
		default:
			err = fmt.Errorf("%v is not supported", premise)
		}
		if err != nil {
			return r, err
		}
	}
	if c.Transform != nil {
		err = transform(&r, *c.Transform)
	}
	return r, err
}

var operations = map[string]datalog.Arithmetic{
	symbols.Plus.Symbol:  datalog.Sum,
	symbols.Minus.Symbol: datalog.Difference,
	symbols.Mult.Symbol:  datalog.Product,
	symbols.Div.Symbol:   datalog.Quotient,
	symbols.Mod.Symbol:   datalog.Remainder,
}

func let(r *datalog.Rule, result ast.BaseTerm, f ast.ApplyFn) error {
	op, ok := operations[f.Function.Symbol]
	if !ok {
		return fmt.Errorf("%s is not supported", f.Function.Symbol)
	}
	if len(f.Args) != 2 {
		return fmt.Errorf("%s takes two arguments here", f.Function.Symbol)
	}
	var terms [3]datalog.Term
	for i, x := range []ast.BaseTerm{result, f.Args[0], f.Args[1]} {
		var err error
		if terms[i], err = term(x); err != nil {
			return err
		}
	}
	r.Let = append(r.Let, datalog.Let{Result: terms[0], Op: op, Left: terms[1], Right: terms[2]})
	return nil
}

var reducers = map[string]datalog.Reducer{
	symbols.Count.Symbol: datalog.Count,
	symbols.Sum.Symbol:   datalog.Total,
	symbols.Min.Symbol:   datalog.Least,
	symbols.Max.Symbol:   datalog.Greatest,
}

// transform reads what follows |>, i.e. values computed for each instance, or groups.
func transform(r *datalog.Rule, t ast.Transform) error {
	if t.Next != nil {
		return errors.New("a single transform is supported: use another rule for the next one")
	}
	if t.IsLetTransform() {
		for _, s := range t.Statements {
			if err := let(r, *s.Var, s.Fn); err != nil {
				return err
			}
		}
		return nil
	}
	r.Aggregate = &datalog.Aggregate{}
	for i, s := range t.Statements {
		if i == 0 {
			if s.Fn.Function.Symbol != symbols.GroupBy.Symbol {
				return fmt.Errorf("%s is not supported", s.Fn.Function.Symbol)
			}
			for _, x := range s.Fn.Args {
				by, err := term(x)
				if err != nil {
					return err
				}
				if by.Variable == "" {
					return fmt.Errorf("a group is made by variables, and %v is not one", by)
				}
				r.Aggregate.By = append(r.Aggregate.By, by)
			}
			continue
		}
		op, ok := reducers[s.Fn.Function.Symbol]
		if !ok || s.Var == nil {
			return fmt.Errorf("%v is not supported", s.Fn)
		}
		x := datalog.Result{Variable: s.Var.Symbol, Op: op}
		if len(s.Fn.Args) != 1 && op != datalog.Count || len(s.Fn.Args) != 0 && op == datalog.Count {
			return fmt.Errorf("%v has a wrong number of arguments", s.Fn)
		}
		if op != datalog.Count {
			var err error
			if x.Of, err = term(s.Fn.Args[0]); err != nil {
				return err
			}
		}
		r.Aggregate.Results = append(r.Aggregate.Results, x)
	}
	return nil
}

var comparisons = map[string]datalog.Op{
	":lt": datalog.Less,
	":le": datalog.LessOrEqual,
	":gt": datalog.Greater,
	":ge": datalog.GreaterOrEqual,
}

func compare(r *datalog.Rule, left ast.BaseTerm, op datalog.Op, right ast.BaseTerm) error {
	a, err := term(left)
	if err != nil {
		return err
	}
	b, err := term(right)
	r.Where = append(r.Where, datalog.Condition{Left: a, Op: op, Right: b})
	return err
}

func atom(a ast.Atom) (datalog.Atom, error) {
	o := datalog.Atom{Predicate: a.Predicate.Symbol}
	if strings.HasPrefix(o.Predicate, ":") {
		return o, fmt.Errorf("%s is not supported", o.Predicate)
	}
	for _, x := range a.Args {
		t, err := term(x)
		if err != nil {
			return o, err
		}
		o.Args = append(o.Args, t)
	}
	return o, nil
}

func term(x ast.BaseTerm) (datalog.Term, error) {
	switch x := x.(type) {
	case ast.Variable:
		return datalog.Var(x.Symbol), nil
	case ast.Constant:
		switch x.Type {
		case ast.NameType:
			return datalog.Const(datalog.Name(x.Symbol)), nil
		case ast.StringType:
			return datalog.Const(datalog.String(x.Symbol)), nil
		case ast.NumberType:
			return datalog.Const(datalog.Number(x.NumValue)), nil
		}
	}
	return datalog.Term{}, fmt.Errorf("%v is neither a name, a string, a number nor a variable", x)
}
