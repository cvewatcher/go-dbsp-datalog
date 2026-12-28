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
	rules []clean
	run   []clean // the rules to compile: those of level, where rounds may have a copy each
	level []cluster
	copy  map[string]copied // of the predicates that have one by round
}

// copied is a predicate at a round.
type copied struct {
	predicate string
	round     int
}

func check(p Program, rounds int) (*checked, error) {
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
	for i, r := range p.Rules {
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
		s.from = i
		c.rules = append(c.rules, s)
	}
	if faults != nil {
		return nil, errors.Join(faults...)
	}

	if err := c.order(rounds); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProgram, err)
	}
	return c, nil
}

// order puts the rules in clusters. Those that depend on their own negation have to go by
// rounds, which have a copy of the rules each when they are bounded.
func (c *checked) order(last int) (err error) {
	c.run = c.rules
	if c.level, err = levels(c.rules); err != nil {
		return err
	}
	unrolled := map[int]bool{}
	c.copy = map[string]copied{}
	var copies []clean
	for _, l := range c.level {
		if !l.negates {
			continue
		}
		if last <= 0 {
			if err := rounds(l, c.rules); err != nil {
				return err
			}
			continue
		}
		u, err := unroll(l, c.rules, last, separatorOf(c.arity))
		if err != nil {
			return err
		}
		copies = append(copies, u.rules...)
		for _, p := range l.predicates {
			for k := range last + 1 {
				c.copy[u.name(p, k)] = copied{p, k}
			}
		}
		for _, i := range l.rules {
			unrolled[i] = true
			// For Firings, which read the rule itself
			r := &c.rules[i]
			k := r.Head.Args[u.round[r.Head.Predicate]]
			r.Where = append(slices.Clone(r.Where),
				Condition{Const(Number(0)), LessOrEqual, k},
				Condition{k, LessOrEqual, Const(Number(int64(last)))},
			)
		}
	}
	if copies == nil {
		return nil
	}
	c.run = copies
	for i, r := range c.rules {
		if !unrolled[i] {
			c.run = append(c.run, r)
		}
	}
	c.level, err = levels(c.run)
	return err
}

// clean is a rule without equalities. When its head has aggregates, a variable takes the
// place of each, and the group tells what gives its value.
type clean struct {
	Rule
	group *group
	from  int // its index in Program.Rules, or -1
}

type group struct {
	by      []Term // variables whose values make a group, or none for a single one
	results []result
}

type result struct {
	variable string // e.g. sum(Y), which is not the name of another one
	op       Reducer
	of       Term // but for Count
}

// all lists the variables, those of the group being the last ones.
func (r clean) all() []string {
	all := r.Variables()
	if r.group != nil {
		for _, x := range r.group.results {
			all = append(all, x.variable)
		}
	}
	return all
}

// simplify replaces what equals something else, and checks that every variable gets
// its values from Body.
func simplify(r Rule) (clean, error) {
	if err := r.aggregates(); err != nil {
		return clean{}, err
	}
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
			return clean{}, fmt.Errorf("no comparison %q", w.Op)
		}
		if w.Left.isAny() || w.Right.isAny() {
			return clean{}, fmt.Errorf("%s has no value to compare", Any)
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
			return clean{}, errors.New("never holds")
		}
	}

	atoms := func(all []Atom) (same []Atom) {
		for _, a := range all {
			args := make([]Term, len(a.Args))
			for i, t := range a.Args {
				args[i] = value(t)
			}
			same = append(same, Atom{a.Predicate, args})
		}
		return
	}
	s := clean{Rule: Rule{Body: atoms(r.Body), Not: atoms(r.Not)}}
	for _, w := range where {
		s.Where = append(s.Where, Condition{value(w.Left), w.Op, value(w.Right)})
	}
	for _, l := range r.Let {
		if !l.Op.known() {
			return clean{}, fmt.Errorf("no operation %q", l.Op)
		}
		if l.Result.isAny() {
			return clean{}, fmt.Errorf("%s is not a name for the result of %s", Any, l.Op)
		}
		s.Let = append(s.Let, Let{value(l.Result), l.Op, value(l.Left), value(l.Right)})
	}

	if !r.Groups() {
		s.Head = atoms([]Atom{r.Head})[0]
		return s, s.bound()
	}
	s.Head.Predicate, s.group = r.Head.Predicate, &group{}
	for _, t := range r.Head.Args {
		if t.Reducer == "" {
			t = value(t)
			if t.Variable != "" && !slices.Contains(s.group.by, t) {
				s.group.by = append(s.group.by, t)
			}
			s.Head.Args = append(s.Head.Args, t)
			continue
		}
		x := result{variable: t.String(), op: t.Reducer}
		if t.Reducer != Count {
			x.of = value(Var(t.Variable))
		}
		if !slices.Contains(s.group.results, x) {
			s.group.results = append(s.group.results, x)
		}
		s.Head.Args = append(s.Head.Args, Var(x.variable))
	}
	return s, s.bound()
}

// aggregates checks that they are in the head, and well formed.
func (r Rule) aggregates() error {
	for _, t := range r.Head.Args {
		if t.Reducer == "" {
			continue
		}
		if !t.Reducer.known() {
			return fmt.Errorf("no aggregate %q", t.Reducer)
		}
		if (t.Reducer == Count) != (t.Variable == "") {
			return fmt.Errorf("%v: count takes no variable, and the others take one", t)
		}
	}
	var others []Term
	for _, a := range slices.Concat(r.Body, r.Not) {
		others = append(others, a.Args...)
	}
	for _, w := range r.Where {
		others = append(others, w.Left, w.Right)
	}
	for _, l := range r.Let {
		others = append(others, l.Result, l.Left, l.Right)
	}
	for _, t := range others {
		if t.Reducer != "" {
			return fmt.Errorf("%v is not in the head", t)
		}
	}
	return nil
}

// bound checks that every variable has a value where it is read.
func (r clean) bound() error {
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
	if r.group == nil {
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
	for _, x := range r.group.results {
		if err := check(x.of); err != nil {
			return err
		}
	}
	return check(r.group.by...)
}
