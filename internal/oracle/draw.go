package oracle

import (
	"fmt"
	"math/rand/v2"
	"slices"

	datalog "github.com/rhizophora/go-dbsp-datalog"
)

// source gives choices from bytes. Once there are none, it gives those of then, or 0.
type source struct {
	bytes  []byte
	then   *rand.Rand
	values []datalog.Value // that programs and facts have
}

func (s *source) next(n int) int {
	if len(s.bytes) == 0 {
		if s.then != nil {
			return s.then.IntN(n)
		}
		return 0
	}
	b := s.bytes[0]
	s.bytes = s.bytes[1:]
	return int(b) % n
}

// lastRound is the one of the programs whose rounds are bounded.
const lastRound = 3

// Shapes of the programs that are drawn.
const (
	Stratified = iota // has a meaning, by construction
	Rounds            // has a meaning too, though a predicate may depend on its own negation
	Almost            // rounds that a rule may not respect
	Free              // may have none
	Cycles            // rounds up to lastRound, which a predicate may go through by itself
	shapes
)

var (
	mixed = []datalog.Value{
		datalog.Number(0), datalog.Number(1), datalog.Number(2), datalog.Number(3), datalog.Symbol("n"), datalog.String("s"),
	}
	integers = []datalog.Value{
		datalog.Number(0), datalog.Number(1), datalog.Number(2), datalog.Number(3), datalog.Number(-1), datalog.Number(-7),
	}
	operations = []datalog.Arithmetic{datalog.Sum, datalog.Difference, datalog.Product, datalog.Quotient, datalog.Remainder}
	reducers   = []datalog.Reducer{datalog.Count, datalog.Total, datalog.Least, datalog.Greatest}
)

// largest is the greatest result of an operation, in absolute value: a rule that counts would
// not end otherwise.
const largest = 20

var ops = []datalog.Op{
	datalog.Equal, datalog.Different, datalog.Less, datalog.LessOrEqual, datalog.Greater, datalog.GreaterOrEqual,
}

// draw gives a program, its shape, and facts to begin with.
func (s *source) draw() (datalog.Program, int, []datalog.Fact) {
	shape := s.next(shapes)
	if s.values = mixed; s.next(3) == 0 {
		s.values = integers
	}
	most := 3 // of anything
	if shape == Almost {
		most = 1 // small programs, as what is wrong needs several rules that agree
	}
	var p datalog.Program
	var facts []datalog.Fact
	var names []string
	var arity []int
	for i := range 3 {
		names, arity = append(names, fmt.Sprint("e", i)), append(arity, 1+s.next(most))
		p.Inputs = append(p.Inputs, datalog.Relation{Predicate: names[i], Arity: arity[i]})
	}
	for i := range 1 + s.next(4) {
		names, arity = append(names, fmt.Sprint("d", i)), append(arity, 1+s.next(most))
	}
	for head := 3; head < len(names); head++ {
		for range 1 + s.next(3) {
			facts = append(facts, s.grow(&p, func() datalog.Rule { return s.rule(shape, most, head, names, arity) })...)
		}
	}
	return p, shape, facts
}

// grow adds a rule, and gives facts for which it holds. Rules without any are drawn
// again, a few times: a rule that never holds tests nothing. This is an idea of C. Zhang
// et al., Finding Cross-Rule Optimization Bugs in Datalog Engines, OOPSLA 2024,
// https://doi.org/10.1145/3649815.
func (s *source) grow(p *datalog.Program, rule func() datalog.Rule) []datalog.Fact {
	at := len(p.Rules)
	p.Rules = append(p.Rules, datalog.Rule{})
	for range 4 {
		r := rule()
		p.Rules[at] = r
		facts := s.support(*p, r, binding{}, 3)
		m, _ := Perfect(*p, facts)
		held := false
		instances(r, m, m, func(binding) { held = true })
		if held {
			return facts
		}
	}
	return nil
}

func (s *source) rule(shape, most, head int, names []string, arity []int) (r datalog.Rule) {
	known := map[string]bool{}
	var k datalog.Term // the round of the head, if any
	rounds := shape == Rounds || shape == Almost || shape == Cycles
	if rounds {
		// A round comes from an input
		k = datalog.Var("K")
		known["K"] = true
		in := s.next(3)
		a := datalog.Atom{Predicate: names[in]}
		for i := range arity[in] {
			if i == 0 {
				a.Args = append(a.Args, k)
			} else {
				a.Args = append(a.Args, s.term(known, false))
			}
		}
		r.Body = append(r.Body, a)
	}
	constant := shape == Almost && s.next(2) == 0
	if constant {
		k = datalog.Const(s.values[s.next(2)])
	}
	grouped := (shape == Stratified || shape == Free) && s.next(4) == 0
	atom := func(negated bool) datalog.Atom {
		to := len(names)
		if shape == Stratified {
			if to = head + 1; negated || grouped {
				to = head
			}
		}
		b := s.next(to)
		a := datalog.Atom{Predicate: names[b]}
		for i := range arity[b] {
			if i > 0 || !rounds || b < 3 {
				a.Args = append(a.Args, s.term(known, negated))
				continue
			}
			before := b < head
			if shape == Cycles { // two by two, they may depend on each other
				before = b/2 < head/2 || b/2 == head/2 && !negated
			}
			if before && s.next(2) == 0 || shape == Almost && s.next(3) == 0 { // the same round
				a.Args = append(a.Args, k)
				continue
			}
			j := datalog.Var("J")
			if negated && !known["J"] || constant {
				j = datalog.Const(s.values[s.next(2)])
			}
			known[j.Variable] = true
			a.Args = append(a.Args, j)
			if constant {
				continue
			}
			if s.next(3) == 0 { // K = J + 1, or J = K - 1
				one := datalog.Const(datalog.Number(int64(1 + s.next(2))))
				if shape == Almost && s.next(3) == 0 {
					one = datalog.Const(datalog.Number(int64(-s.next(2))))
				}
				l := datalog.Let{Result: k, Op: datalog.Sum, Left: j, Right: one}
				if s.next(2) == 0 {
					l = datalog.Let{Result: j, Op: datalog.Difference, Left: k, Right: one}
				}
				r.Let = append(r.Let, l)
				continue
			}
			earlier := datalog.Condition{Left: j, Op: datalog.Less, Right: k}
			if shape == Almost && s.next(8) == 0 {
				earlier.Op = ops[1+s.next(5)]
			}
			r.Where = append(r.Where, earlier)
		}
		return a
	}
	for range s.next(most + 1) {
		r.Body = append(r.Body, atom(false))
	}
	for range s.next(min(most+1, 3)) {
		r.Not = append(r.Not, atom(true))
	}
	for range s.next(most) {
		c := datalog.Condition{Left: s.bound(known), Op: ops[s.next(len(ops))], Right: s.bound(known)}
		if c.Op == datalog.Equal && s.next(2) == 0 {
			c.Left = datalog.Var("Z")
			known["Z"] = true
		}
		r.Where = append(r.Where, c)
	}
	if s.next(3) == 0 {
		s.operation(&r, known, func() datalog.Term { return s.bound(known) })
	}
	r.Head = datalog.Atom{Predicate: names[head]}
	if grouped && len(r.Body) > 0 {
		s.group(&r, arity[head], known, func() datalog.Term { return s.bound(known) })
		return r
	}
	if shape == Free && s.next(16) == 0 { // a rule to refuse, unless a constant takes its place
		known["D"] = true
	}
	for i := range arity[head] {
		if i == 0 && rounds {
			r.Head.Args = append(r.Head.Args, k)
		} else {
			r.Head.Args = append(r.Head.Args, s.bound(known))
		}
	}
	return r
}

// operation adds one to the rule, whose result is a new variable or one that is known.
func (s *source) operation(r *datalog.Rule, known map[string]bool, bound func() datalog.Term) {
	l := datalog.Let{Op: operations[s.next(len(operations))], Left: bound(), Right: bound(), Result: datalog.Var("R")}
	if s.next(4) == 0 {
		l.Result = bound()
	} else {
		known["R"] = true
	}
	r.Let = append(r.Let, l)
	r.Where = append(r.Where,
		datalog.Condition{Left: datalog.Const(datalog.Number(-largest)), Op: datalog.LessOrEqual, Right: l.Result},
		datalog.Condition{Left: l.Result, Op: datalog.LessOrEqual, Right: datalog.Const(datalog.Number(largest))})
}

// group makes groups of what the rule holds for, by some of the arguments of its head. The
// others are results.
func (s *source) group(r *datalog.Rule, arity int, known map[string]bool, bound func() datalog.Term) {
	for i, a := range r.Body {
		for j, t := range a.Args {
			if t.Variable == datalog.Any {
				name := fmt.Sprintf("N%d%d", i, j)
				known[name] = true
				r.Body[i].Args[j] = datalog.Var(name)
			}
		}
	}
	for i := range arity {
		t := bound()
		if i < arity-1 && s.next(2) == 0 {
			r.Head.Args = append(r.Head.Args, t)
			continue
		}
		op := reducers[s.next(len(reducers))]
		if t.Variable == "" {
			op = datalog.Count
		}
		if op == datalog.Count {
			t.Variable = ""
		}
		r.Head.Args = append(r.Head.Args, datalog.Aggregate(op, t.Variable))
	}
}

func (s *source) term(known map[string]bool, negated bool) datalog.Term {
	switch n := s.next(8); {
	case n == 0:
		return datalog.Var(datalog.Any)
	case n == 1:
		return datalog.Const(s.values[s.next(len(s.values))])
	case negated:
		return s.bound(known)
	default:
		v := "ABCD"[s.next(4):][:1]
		known[v] = true
		return datalog.Var(v)
	}
}

// bound gives a variable that has a value, or a constant.
func (s *source) bound(known map[string]bool) datalog.Term {
	v := "ABCD"[s.next(4):][:1]
	if known[v] {
		return datalog.Var(v)
	}
	if s.next(2) == 0 && known["Z"] {
		return datalog.Var("Z")
	}
	if s.next(2) == 0 && known["R"] {
		return datalog.Var("R")
	}
	return datalog.Const(s.values[s.next(len(s.values))])
}

func (s *source) fact(p datalog.Program) datalog.Fact {
	in := p.Inputs[s.next(len(p.Inputs))]
	f := datalog.Fact{Predicate: in.Predicate}
	for range in.Arity {
		f.Args = append(f.Args, s.values[s.next(len(s.values))])
	}
	return f
}

// support gives facts for which the rule holds, as far as negations let it: random facts
// seldom agree with all the atoms of a rule.
func (s *source) support(p datalog.Program, r datalog.Rule, b binding, depth int) (facts []datalog.Fact) {
	b.meet(r) // what the head says may give values to others
	for _, a := range r.Body {
		for _, t := range a.Args {
			if _, ok := b[t.Variable]; t.Variable == "" || t.Variable == datalog.Any || ok {
				continue
			}
			for range 4 {
				b[t.Variable] = s.values[s.next(len(s.values))]
				if !b.excluded(r.Where) {
					break
				}
			}
			b.meet(r)
		}
	}
	for _, a := range r.Body {
		f := datalog.Fact{Predicate: a.Predicate}
		for i, v := range b.fill(a).Args {
			if a.Args[i].Variable == datalog.Any {
				v = s.values[s.next(len(s.values))]
			}
			f.Args = append(f.Args, v)
		}
		var by []datalog.Rule
		for _, r := range p.Rules {
			if r.Head.Predicate == a.Predicate {
				by = append(by, r)
			}
		}
		if slices.ContainsFunc(p.Inputs, func(in datalog.Relation) bool { return in.Predicate == a.Predicate }) {
			facts = append(facts, f)
		} else if by != nil && depth > 0 {
			next := by[s.next(len(by))]
			head := next.Head
			head.Args = slices.Clone(head.Args)
			for i, t := range head.Args {
				if t.Reducer != "" { // what groups give is not chosen
					head.Args[i] = datalog.Var(datalog.Any)
				}
			}
			if b, ok := (binding{}).match(head, f); ok {
				facts = append(facts, s.support(p, next, b, depth-1)...)
			}
		}
	}
	return
}
