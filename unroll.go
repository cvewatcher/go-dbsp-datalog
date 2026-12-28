package datalog

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// unroll gives each round, from 0 to last, its own copy of the rules of a cluster that
// negates itself. What a round reads of the ones before is then done when it starts, and
// the copies of a round are an ordinary stratified program: positive atoms may make a
// cycle in it.
//
// The predicates of the cluster gather their copies, for the rules that read them.
func unroll(c cluster, rules []clean, last int, separator string) (*unrolling, error) {
	round, ok := chooseRounds(c, rules, stratifiedWithin)
	if !ok {
		return nil, fmt.Errorf("%s depends on its own negation: this needs an argument that is a round, that grows "+
			"from the body to the head (J < K, or K = J + 1) or stays, and no negation in a cycle within a round",
			strings.Join(c.predicates, ", "))
	}
	u := &unrolling{c, round, separator, nil}
	for k := range last + 1 {
		for _, i := range c.rules {
			r := rules[i]
			if s, ok := with(r, r.Head.Args[round[r.Head.Predicate]], k); ok {
				u.copies(s, k)
			}
		}
	}
	u.prune()

	concluded := u.concluded()
	for _, p := range c.predicates {
		n := arityOf(p, c, rules)
		gathered := false
		for k := range last + 1 {
			if !concluded[u.name(p, k)] {
				continue
			}
			args := make([]Term, n)
			for i := range args {
				args[i] = Var(fmt.Sprint("A", i))
			}
			args[round[p]] = Const(Number(int64(k)))
			u.rules = append(u.rules, clean{from: -1, Rule: Rule{Head: Atom{p, args}, Body: []Atom{{u.name(p, k), args}}}})
			gathered = true
		}
		if !gathered { // an empty relation
			zero := Const(Number(0))
			u.rules = append(u.rules, clean{from: -1, Rule: Rule{
				Head:  Atom{p, slices.Repeat([]Term{zero}, n)},
				Where: []Condition{{zero, Less, zero}},
			}})
		}
	}
	return u, nil
}

type unrolling struct {
	cluster
	round     map[string]int
	separator string
	rules     []clean
}

func (u *unrolling) name(predicate string, round int) string {
	return fmt.Sprint(predicate, u.separator, round)
}

// copies adds a rule whose head is at round k, for each of the rounds that it may read.
func (u *unrolling) copies(r clean, k int) {
	at := func(a Atom) Term { return a.Args[u.round[a.Predicate]] }
	for _, a := range slices.Concat(r.Body, r.Not) {
		if !u.reads(a) || at(a).Variable == "" {
			continue
		}
		j := at(a)
		for before := range k {
			if s, ok := with(r, j, before); ok {
				u.copies(s, k)
			}
		}
		if slices.ContainsFunc(r.Body, func(a Atom) bool { return u.reads(a) && at(a) == j }) {
			return
		}
		// It may also be a number below 0, a round at which nothing holds
		r.Not = slices.DeleteFunc(slices.Clone(r.Not), func(a Atom) bool { return u.reads(a) && at(a) == j })
		r.Where = append(slices.Clone(r.Where), Condition{j, Less, Const(Number(0))})
		u.copies(r, k)
		return
	}

	rename := func(all []Atom) (named []Atom, missing bool) {
		for _, a := range all {
			if u.reads(a) {
				n := at(a).Constant
				if n.kind != NumberKind || n.number < 0 || n.number > int64(k) {
					missing = true
					continue
				}
				a.Predicate = u.name(a.Predicate, int(n.number))
			}
			named = append(named, a)
		}
		return
	}
	body, never := rename(r.Body)
	if never {
		return
	}
	r.Body = body
	r.Not, _ = rename(r.Not)
	r.Head.Predicate = u.name(r.Head.Predicate, k)
	u.rules = append(u.rules, r)
}

func (u *unrolling) concluded() map[string]bool {
	all := map[string]bool{}
	for _, r := range u.rules {
		all[r.Head.Predicate] = true
	}
	return all
}

// prune removes the rules that read a copy which no rule concludes.
func (u *unrolling) prune() {
	for before := -1; before != len(u.rules); {
		before = len(u.rules)
		concluded := u.concluded()
		empty := func(a Atom) bool {
			return strings.Contains(a.Predicate, u.separator) && !concluded[a.Predicate]
		}
		u.rules = slices.DeleteFunc(u.rules, func(r clean) bool { return slices.ContainsFunc(r.Body, empty) })
		for i := range u.rules {
			u.rules[i].Not = slices.DeleteFunc(u.rules[i].Not, empty)
		}
	}
}

// with gives a number to a term, then to the variables that depend on it by a sum or a
// difference. It tells false when the rule then never holds.
func with(r clean, t Term, n int) (clean, bool) {
	value := Const(Number(int64(n)))
	if t.Variable == "" {
		return r, t == value
	}
	r = r.replace(t, value)
	for i := 0; i < len(r.Let); {
		unknown, result, ok := r.Let[i].solve()
		switch {
		case !ok || unknown != nil && unknown.Variable == "" && unknown.Constant != result:
			return clean{}, false
		case unknown == nil:
			i++
		default:
			r.Let = slices.Delete(r.Let, i, i+1)
			if unknown.Variable != "" {
				r = r.replace(*unknown, Const(result))
				i = 0
			}
		}
	}
	never := false
	r.Where = slices.DeleteFunc(r.Where, func(w Condition) bool {
		known := w.Left.Variable == "" && w.Right.Variable == ""
		never = never || known && !w.met()
		return known
	})
	return r, !never
}

// replace gives a copy of the rule with a term in the place of another.
func (r clean) replace(old, term Term) clean {
	put := func(t Term) Term {
		if t == old {
			return term
		}
		return t
	}
	atoms := func(all []Atom) (same []Atom) {
		for _, a := range all {
			args := make([]Term, len(a.Args))
			for i, t := range a.Args {
				args[i] = put(t)
			}
			same = append(same, Atom{a.Predicate, args})
		}
		return
	}
	s := clean{from: r.from, Rule: Rule{Head: atoms([]Atom{r.Head})[0], Body: atoms(r.Body), Not: atoms(r.Not)}}
	for _, w := range r.Where {
		s.Where = append(s.Where, Condition{put(w.Left), w.Op, put(w.Right)})
	}
	for _, l := range r.Let {
		s.Let = append(s.Let, Let{put(l.Result), l.Op, put(l.Left), put(l.Right)})
	}
	return s
}

func (c Condition) met() bool {
	order := c.Left.Constant.Compare(c.Right.Constant)
	if c.Op == Different {
		return order != 0
	}
	return c.Op.holds(order)
}

// solve gives the term that the two others decide, if there is one, and its value. It
// tells false when they have none.
func (l Let) solve() (unknown *Term, value Value, ok bool) {
	known := func(a, b Term) bool { return a.Variable == "" && b.Variable == "" }
	switch {
	case known(l.Left, l.Right):
		value, ok = l.Op.of(l.Left.Constant, l.Right.Constant)
		return &l.Result, value, ok

	case l.Op == Sum && known(l.Result, l.Right):
		value, ok = Difference.of(l.Result.Constant, l.Right.Constant)
		return &l.Left, value, ok

	case l.Op == Sum && known(l.Result, l.Left):
		value, ok = Difference.of(l.Result.Constant, l.Left.Constant)
		return &l.Right, value, ok

	case l.Op == Difference && known(l.Result, l.Right):
		value, ok = Sum.of(l.Result.Constant, l.Right.Constant)
		return &l.Left, value, ok

	case l.Op == Difference && known(l.Result, l.Left):
		value, ok = Difference.of(l.Left.Constant, l.Result.Constant)
		return &l.Right, value, ok
	}
	return nil, Value{}, true
}

// separatorOf is a text that no predicate contains.
func separatorOf(predicates map[string]int) string {
	s := "@"
	for slices.ContainsFunc(slices.Collect(maps.Keys(predicates)), func(p string) bool { return strings.Contains(p, s) }) {
		s += "@"
	}
	return s
}
