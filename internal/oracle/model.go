// Package oracle computes the meaning of a program from its definition, slowly, and
// compares it with what an engine says. It shares nothing with the compiler.
package oracle

import (
	"fmt"
	"maps"
	"math/big"
	"slices"

	datalog "github.com/rhizophora/go-dbsp-datalog"
)

// Model is a set of facts.
type Model struct {
	by  map[string][]datalog.Fact
	has map[string]bool
}

// NewModel returns the set of these facts.
func NewModel(facts ...datalog.Fact) *Model {
	m := &Model{map[string][]datalog.Fact{}, map[string]bool{}}
	for _, f := range facts {
		m.add(f)
	}
	return m
}

func (m *Model) add(f datalog.Fact) bool {
	if m.has[f.String()] {
		return false
	}
	m.has[f.String()] = true
	m.by[f.Predicate] = append(m.by[f.Predicate], f)
	return true
}

// Perfect gives the model of the program for these facts. It tells false when some are
// neither true nor false, which no program that Compile accepts may have.
//
// What groups give is taken as facts, computed again from the model until it is the same.
// It does not become the same when a predicate depends on itself through a group.
func Perfect(p datalog.Program, facts []datalog.Fact) (*Model, bool) {
	var given *Model
	for range len(p.Rules) + 2 {
		all := slices.Clone(facts)
		if given != nil {
			for _, f := range given.by {
				all = append(all, f...)
			}
		}
		m, total := alternate(p, all)
		next := NewModel()
		for _, r := range p.Rules {
			if r.Groups() {
				grouped(r, m, func(b binding, _ []binding) { next.add(b.fill(r.Head)) })
			}
		}
		if len(next.has) == 0 || given != nil && maps.Equal(next.has, given.has) {
			return m, total
		}
		given = next
	}
	return given, false
}

// alternate is the alternating fixpoint of Van Gelder (1993), for the rules that do not
// make groups.
func alternate(p datalog.Program, facts []datalog.Fact) (*Model, bool) {
	sure := NewModel()
	for {
		possible := least(p, facts, sure)
		next := least(p, facts, possible)
		if len(next.has) == len(sure.has) {
			return next, len(next.has) == len(possible.has)
		}
		sure = next
	}
}

// least gives what follows from the facts, a negated atom being read in absent.
func least(p datalog.Program, facts []datalog.Fact, absent *Model) *Model {
	m := NewModel(facts...)
	for more := true; more; {
		more = false
		for _, r := range p.Rules {
			if r.Groups() {
				continue
			}
			var found []datalog.Fact
			instances(r, m, absent, func(b binding) { found = append(found, b.fill(r.Head)) })
			for _, f := range found {
				more = m.add(f) || more
			}
		}
	}
	return m
}

type binding map[string]datalog.Value

func (b binding) fill(a datalog.Atom) datalog.Fact {
	f := datalog.Fact{Predicate: a.Predicate}
	for _, t := range a.Args {
		switch {
		case t.Reducer != "":
			f.Args = append(f.Args, b[t.String()])
		case t.Variable == "":
			f.Args = append(f.Args, t.Constant)
		default:
			f.Args = append(f.Args, b[t.Variable])
		}
	}
	return f
}

// match completes the binding for the atom to be the fact.
func (b binding) match(a datalog.Atom, f datalog.Fact) (binding, bool) {
	n := binding{}
	for k, v := range b {
		n[k] = v
	}
	for i, t := range a.Args {
		if t.Variable == datalog.Any {
			continue
		}
		v, known := n[t.Variable]
		if t.Variable == "" {
			v, known = t.Constant, true
		}
		if known && v != f.Args[i] {
			return nil, false
		}
		if t.Variable != "" {
			n[t.Variable] = f.Args[i]
		}
	}
	return n, true
}

// instances calls yield for each way in which the body of the rule holds.
func instances(r datalog.Rule, m, absent *Model, yield func(binding)) {
	var join func(int, binding)
	join = func(i int, b binding) {
		if i < len(r.Body) {
			for _, f := range m.by[r.Body[i].Predicate] {
				if n, ok := b.match(r.Body[i], f); ok {
					join(i+1, n)
				}
			}
			return
		}
		if !b.meet(r) {
			return
		}
		for _, a := range r.Not {
			for _, f := range absent.by[a.Predicate] {
				if _, ok := b.match(a, f); ok {
					return
				}
			}
		}
		yield(b)
	}
	join(0, binding{})
}

// grouped calls yield for each group of the rule, with its results and its instances. The
// result of sum(Y) has this name.
func grouped(r datalog.Rule, m *Model, yield func(binding, []binding)) {
	by := datalog.Atom{Args: slices.Clone(r.Head.Args)}
	by.Args = slices.DeleteFunc(by.Args, func(t datalog.Term) bool { return t.Reducer != "" })
	groups, seen := map[string][]binding{}, map[string]bool{}
	instances(r, m, m, func(b binding) {
		if s := fmt.Sprint(b); !seen[s] { // fmt sorts the keys
			seen[s] = true
			k := b.fill(by).String()
			groups[k] = append(groups[k], b)
		}
	})
next:
	for _, all := range groups {
		g := binding{}
		for _, t := range r.Head.Args {
			if t.Reducer == "" {
				if t.Variable != "" {
					g[t.Variable] = all[0][t.Variable]
				}
				continue
			}
			var values []datalog.Value
			for _, b := range all {
				values = append(values, b[t.Variable])
			}
			switch t.Reducer {
			case datalog.Count:
				g[t.String()] = datalog.Number(int64(len(all)))
			case datalog.Least:
				g[t.String()] = slices.MinFunc(values, datalog.Value.Compare)
			case datalog.Greatest:
				g[t.String()] = slices.MaxFunc(values, datalog.Value.Compare)
			case datalog.Total:
				sum := new(big.Int)
				for _, v := range values {
					if v.Kind() != datalog.NumberKind {
						continue next
					}
					sum.Add(sum, big.NewInt(v.Number()))
				}
				if !sum.IsInt64() {
					continue next
				}
				g[t.String()] = datalog.Number(sum.Int64())
			}
		}
		yield(g, all)
	}
}

// excluded tells whether a condition whose values are known does not hold.
func (b binding) excluded(where []datalog.Condition) bool {
	return slices.ContainsFunc(where, func(w datalog.Condition) bool {
		_, left := b[w.Left.Variable]
		_, right := b[w.Right.Variable]
		return (left || w.Left.Variable == "") && (right || w.Right.Variable == "") && !b.meet(datalog.Rule{Where: []datalog.Condition{w}})
	})
}

// meet tells whether the conditions and the operations of the rule hold. They give their
// value to the variables that have none.
func (b binding) meet(r datalog.Rule) bool {
	where := r.Where
	of := func(t datalog.Term) (datalog.Value, bool) {
		if t.Variable == "" {
			return t.Constant, true
		}
		v, ok := b[t.Variable]
		return v, ok
	}
	for range len(where) + len(r.Let) {
		for _, l := range r.Let {
			x, left := of(l.Left)
			y, right := of(l.Right)
			if _, known := of(l.Result); known || !left || !right {
				continue
			}
			if v, ok := operate(l.Op, x, y); ok {
				b[l.Result.Variable] = v
			}
		}
		for _, w := range where {
			x, left := of(w.Left)
			y, right := of(w.Right)
			if w.Op == datalog.Equal && left && !right {
				b[w.Right.Variable] = x
			}
			if w.Op == datalog.Equal && right && !left {
				b[w.Left.Variable] = y
			}
		}
	}
	for _, l := range r.Let {
		x, left := of(l.Left)
		y, right := of(l.Right)
		z, known := of(l.Result)
		if v, ok := operate(l.Op, x, y); !left || !right || !known || !ok || v != z {
			return false
		}
	}
	for _, w := range where {
		x, _ := of(w.Left)
		y, _ := of(w.Right)
		order := x.Compare(y)
		if !map[datalog.Op]bool{
			datalog.Equal: order == 0, datalog.Different: order != 0,
			datalog.Less: order < 0, datalog.LessOrEqual: order <= 0,
			datalog.Greater: order > 0, datalog.GreaterOrEqual: order >= 0,
		}[w.Op] {
			return false
		}
	}
	return true
}

// operate computes with integers of any size, and tells whether the result is a Number.
func operate(op datalog.Arithmetic, x, y datalog.Value) (datalog.Value, bool) {
	if x.Kind() != datalog.NumberKind || y.Kind() != datalog.NumberKind {
		return datalog.Value{}, false
	}
	a, b := big.NewInt(x.Number()), big.NewInt(y.Number())
	switch op {
	case datalog.Sum:
		a.Add(a, b)
	case datalog.Difference:
		a.Sub(a, b)
	case datalog.Product:
		a.Mul(a, b)
	case datalog.Quotient:
		if b.Sign() == 0 {
			return datalog.Value{}, false
		}
		a.Quo(a, b)
	case datalog.Remainder:
		if b.Sign() == 0 {
			return datalog.Value{}, false
		}
		a.Rem(a, b)
	}
	return datalog.Number(a.Int64()), a.IsInt64()
}

// firings gives those of the program in the model.
func firings(p datalog.Program, m *Model) map[string]bool {
	all := map[string]bool{}
	for i, r := range p.Rules {
		fire := func(head, b binding) {
			filled := func(atoms []datalog.Atom) (all []datalog.Atom) {
				for _, a := range atoms {
					x := datalog.Atom{Predicate: a.Predicate}
					for i, v := range b.fill(a).Args {
						t := datalog.Const(v)
						if a.Args[i].Variable == datalog.Any {
							t = a.Args[i]
						}
						x.Args = append(x.Args, t)
					}
					all = append(all, x)
				}
				return
			}
			all[text(datalog.Firing{Rule: i, Head: head.fill(r.Head), Body: filled(r.Body), Not: filled(r.Not)})] = true
		}
		if !r.Groups() {
			instances(r, m, m, func(b binding) { fire(b, b) })
			continue
		}
		grouped(r, m, func(g binding, group []binding) {
			for _, b := range group {
				fire(g, b)
			}
		})
	}
	return all
}

func conclusions(p datalog.Program, m *Model) map[string]bool {
	all := map[string]bool{}
	for name, facts := range m.by {
		if !slices.ContainsFunc(p.Inputs, func(r datalog.Relation) bool { return r.Predicate == name }) {
			for _, f := range facts {
				all[f.String()] = true
			}
		}
	}
	return all
}
