package datalog

import (
	"errors"
	"fmt"
	"slices"
)

// checked is a program that has a meaning.
type checked struct {
	arity map[string]int
	input map[string]bool
	rules []Rule // without equalities, see simplify
	level []cluster
}

func check(p Program) (*checked, error) {
	c := &checked{
		arity: map[string]int{},
		input: map[string]bool{},
	}
	var faults []error
	fault := func(format string, args ...any) {
		faults = append(faults, fmt.Errorf("%w: "+format, append([]any{ErrProgram}, args...)...))
	}

	for _, in := range p.Inputs {
		if c.input[in.Predicate] {
			fault("input %s is there twice", in.Predicate)
		}
		if in.Predicate == "" || in.Arity < 0 {
			fault("input %q with %d arguments", in.Predicate, in.Arity)
		}
		c.input[in.Predicate], c.arity[in.Predicate] = true, in.Arity
	}
	for _, r := range p.Rules {
		if c.input[r.Head.Predicate] {
			fault("%s is an input, which a rule concludes: %v", r.Head.Predicate, r)
			continue
		}
		if n, ok := c.arity[r.Head.Predicate]; ok && n != len(r.Head.Args) {
			fault("%s has %d arguments elsewhere: %v", r.Head.Predicate, n, r)
			continue
		}
		c.arity[r.Head.Predicate] = len(r.Head.Args)
	}
	for _, r := range p.Rules {
		for _, a := range slices.Concat(r.Body, r.Not) {
			if n, ok := c.arity[a.Predicate]; !ok {
				fault("%s is neither an input nor concluded by a rule: %v", a.Predicate, r)
			} else if n != len(a.Args) {
				fault("%s has %d arguments elsewhere: %v", a.Predicate, n, r)
			}
		}
		s, err := simplify(r)
		if err != nil {
			fault("%w: %v", err, r)
			continue
		}
		c.rules = append(c.rules, s)
	}
	if faults != nil {
		return nil, errors.Join(faults...)
	}

	var err error
	if c.level, err = levels(c.rules); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProgram, err)
	}
	return c, nil
}

// simplify replaces what equals something else, and checks that every variable gets
// its values from Body.
func simplify(r Rule) (Rule, error) {
	same := map[string]Term{}
	value := func(t Term) Term {
		for t.Variable != "" {
			next, ok := same[t.Variable]
			if !ok {
				break
			}
			t = next
		}
		return t
	}

	var where []Condition
	for _, w := range r.Where {
		if !w.Op.known() {
			return Rule{}, fmt.Errorf("no comparison %q", w.Op)
		}
		if w.Left.isAny() || w.Right.isAny() {
			return Rule{}, fmt.Errorf("%s has no value to compare", Any)
		}
		if w.Op != Equal {
			where = append(where, w)
			continue
		}
		a, b := value(w.Left), value(w.Right)
		switch {
		case a == b:
		case a.Variable != "":
			same[a.Variable] = b
		case b.Variable != "":
			same[b.Variable] = a
		default:
			return Rule{}, errors.New("never holds")
		}
	}

	replace := func(args []Term) []Term {
		all := make([]Term, len(args))
		for i, t := range args {
			all[i] = value(t)
		}
		return all
	}
	atoms := func(all []Atom) (same []Atom) {
		for _, a := range all {
			same = append(same, Atom{a.Predicate, replace(a.Args)})
		}
		return
	}
	s := Rule{
		Head: atoms([]Atom{r.Head})[0],
		Body: atoms(r.Body),
		Not:  atoms(r.Not),
	}
	for _, w := range where {
		s.Where = append(s.Where, Condition{value(w.Left), w.Op, value(w.Right)})
	}
	for _, l := range r.Let {
		if !l.Op.known() {
			return Rule{}, fmt.Errorf("no operation %q", l.Op)
		}
		if l.Result.isAny() {
			return Rule{}, fmt.Errorf("%s is not a name for the result of %s", Any, l.Op)
		}
		s.Let = append(s.Let, Let{value(l.Result), l.Op, value(l.Left), value(l.Right)})
	}
	if r.Aggregate != nil {
		s.Aggregate = &Aggregate{By: replace(r.Aggregate.By)}
		for _, x := range r.Aggregate.Results {
			x.Of = value(x.Of)
			s.Aggregate.Results = append(s.Aggregate.Results, x)
		}
	}
	return s, s.bound()
}

// bound checks that every variable has a value where it is read.
func (r Rule) bound() error {
	known := map[string]bool{"": true}
	for _, a := range r.Body {
		for _, t := range a.Args {
			known[t.Variable] = !t.isAny()
		}
	}
	for range r.Let { // they may come in any order
		for _, l := range r.Let {
			if known[l.Left.Variable] && known[l.Right.Variable] {
				known[l.Result.Variable] = true
			}
		}
	}
	check := func(terms ...Term) error {
		for _, t := range terms {
			if !known[t.Variable] {
				return fmt.Errorf("%s gets no value from an atom that has to hold", t.Variable)
			}
		}
		return nil
	}

	for _, a := range r.Not {
		if err := check(slices.DeleteFunc(slices.Clone(a.Args), Term.isAny)...); err != nil {
			return err
		}
	}
	for _, w := range r.Where {
		if err := check(w.Left, w.Right); err != nil {
			return err
		}
	}
	for _, l := range r.Let {
		if err := check(l.Left, l.Right); err != nil {
			return err
		}
	}
	if r.Aggregate == nil {
		return check(r.Head.Args...)
	}

	if len(r.Body) == 0 {
		return errors.New("an aggregate needs an atom that has to hold")
	}
	for _, a := range r.Body {
		if slices.ContainsFunc(a.Args, Term.isAny) {
			return fmt.Errorf("%s in a group: give it a name to count its values, or leave it out by another rule", Any)
		}
	}
	if err := check(r.Aggregate.By...); err != nil {
		return err
	}
	results := map[string]bool{"": true}
	for _, t := range r.Aggregate.By {
		results[t.Variable] = true
	}
	for _, x := range r.Aggregate.Results {
		if !x.Op.known() {
			return fmt.Errorf("no reducer %q", x.Op)
		}
		if x.Op != Count {
			if err := check(x.Of); err != nil {
				return err
			}
		}
		if x.Variable == Any || results[x.Variable] || known[x.Variable] {
			return fmt.Errorf("%q cannot name the result of %s: it needs a name of its own", x.Variable, x.Op)
		}
		results[x.Variable] = true
	}
	for _, t := range r.Head.Args {
		if !results[t.Variable] {
			return fmt.Errorf("%s has no single value in a group", t.Variable)
		}
	}
	return nil
}
