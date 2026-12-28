package differential

import (
	_ "embed"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"codeberg.org/TauCeti/mangle-go/ast"
	"codeberg.org/TauCeti/mangle-go/parse"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

//go:embed shared.abnf
var shared string

var sharedSentences = generator(load(shared), "program")

// Shared makes a text that Mangle reads as well, and compares what both read.
func Shared(tape []byte) error {
	text := string(sharedSentences.Generate(tape))
	rules, err := datalog.Parse(text)
	if err != nil {
		return fmt.Errorf("%q: %w", text, err)
	}
	unit, err := parse.Unit(strings.NewReader(text))
	if err != nil {
		return fmt.Errorf("Mangle refuses %q: %w", text, err)
	}
	var want []datalog.Rule
	for _, c := range unit.Clauses {
		r, err := fromMangle(c)
		if err != nil {
			return fmt.Errorf("%q: %w", text, err)
		}
		want = append(want, r)
	}
	if !reflect.DeepEqual(rules, want) {
		return fmt.Errorf("%q is read as %v, and Mangle reads %v", text, rules, want)
	}
	return nil
}

func fromMangle(c ast.Clause) (r datalog.Rule, err error) {
	term := func(x ast.BaseTerm) datalog.Term {
		switch x := x.(type) {
		case ast.Variable:
			return datalog.Var(x.Symbol)
		case ast.Constant:
			switch x.Type {
			case ast.StringType:
				return datalog.Const(datalog.String(x.Symbol))
			case ast.NumberType:
				return datalog.Const(datalog.Number(x.NumValue))
			}
		}
		err = fmt.Errorf("%v is not shared", x)
		return datalog.Term{}
	}
	atom := func(a ast.Atom) datalog.Atom {
		o := datalog.Atom{Predicate: a.Predicate.Symbol}
		for _, x := range a.Args {
			o.Args = append(o.Args, term(x))
		}
		return o
	}
	compare := func(left ast.BaseTerm, op datalog.Op, right ast.BaseTerm) {
		r.Where = append(r.Where, datalog.Condition{Left: term(left), Op: op, Right: term(right)})
	}
	comparisons := map[string]datalog.Op{
		":lt": datalog.Less, ":le": datalog.LessOrEqual, ":gt": datalog.Greater, ":ge": datalog.GreaterOrEqual,
	}
	r.Head = atom(c.Head)
	for _, p := range c.Premises {
		switch p := p.(type) {
		case ast.Atom:
			if op, ok := comparisons[p.Predicate.Symbol]; ok {
				compare(p.Args[0], op, p.Args[1])
			} else {
				r.Body = append(r.Body, atom(p))
			}
		case ast.NegAtom:
			r.Not = append(r.Not, atom(p.Atom))
		case ast.Eq:
			compare(p.Left, datalog.Equal, p.Right)
		case ast.Ineq:
			compare(p.Left, datalog.Different, p.Right)
		default:
			err = fmt.Errorf("%v is not shared", p)
		}
	}
	return
}

var functions = map[datalog.Arithmetic]string{
	datalog.Sum: "fn:plus", datalog.Difference: "fn:minus", datalog.Product: "fn:mult", datalog.Quotient: "fn:div", datalog.Remainder: "fn:mod",
}

// toMangle writes a rule whose values are integers, with what gives a value before what
// reads it, as Mangle asks.
func toMangle(r datalog.Rule) string {
	known := map[string]bool{"": true}
	where, let := slices.Clone(r.Where), slices.Clone(r.Let)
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
			parts = append(parts, fmt.Sprintf("%v = %s(%v, %v)", l.Result, functions[l.Op], l.Left, l.Right))
			return true
		})
	}
	for _, a := range r.Not {
		parts = append(parts, "!"+a.String())
	}
	for _, w := range where {
		parts = append(parts, w.String())
	}

	head := datalog.Atom{Predicate: r.Head.Predicate}
	var by, results []string
	for i, t := range r.Head.Args {
		if t.Reducer == "" {
			if t.Variable != "" && !slices.Contains(by, t.Variable) {
				by = append(by, t.Variable)
			}
			head.Args = append(head.Args, t)
			continue
		}
		name := fmt.Sprint("G", i)
		results = append(results, fmt.Sprintf(", let %s = fn:%v", name, t))
		head.Args = append(head.Args, datalog.Var(name))
	}
	s := head.String()
	if parts != nil {
		s += " :- " + strings.Join(parts, ", ")
	}
	if results != nil {
		s += " |> do fn:group_by(" + strings.Join(by, ", ") + ")" + strings.Join(results, "")
	}
	return s + "."
}
