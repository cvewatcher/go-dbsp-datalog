package oracle

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/cvewatcher/go-dbsp"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

// Many rules share what the compiler makes of them, i.e. indexes and loops. The
// definition is too slow for such programs. What they conclude is thus compared with
// what each of their rules concludes when it is alone in its engine: this is the
// incremental rule evaluation of C. Zhang et al., OOPSLA 2024,
// https://doi.org/10.1145/3649815. It also takes rounds here, and facts that leave.
//
// A fault that a rule has alone is for FuzzEngine to find.

const (
	maxRules = 100
	maxFacts = 150   // of a predicate, beyond which rules conclude all that can be
	oneRule  = 20000 // the budget of a rule alone, which stops products
	allRules = 1 << 20
)

// large is a program, and the facts that change at each step.
type large struct {
	inputs  []datalog.Relation
	levels  []level
	steps   []change
	firings bool
}

// level is a set of predicates that may depend on each other, and on earlier levels.
type level struct {
	predicates []datalog.Relation
	rules      []datalog.Rule
}

type change struct{ insert, remove []datalog.Fact }

// facts are those of each predicate, by their text.
type facts map[string]map[string]datalog.Fact

func (k facts) add(all ...datalog.Fact) (n int) {
	for _, f := range all {
		if k[f.Predicate] == nil {
			k[f.Predicate] = map[string]datalog.Fact{}
		}
		if _, ok := k[f.Predicate][f.String()]; !ok {
			k[f.Predicate][f.String()] = f
			n++
		}
	}
	return
}

// alone gives what a rule concludes from these facts, or how it does, with an engine of its
// own.
func alone(r datalog.Rule, known facts, firings bool) (heads []datalog.Fact, how []string, err error) {
	var p datalog.Program
	var given []datalog.Fact
	for _, a := range slices.Concat(r.Body, r.Not) {
		in := datalog.Relation{Predicate: a.Predicate, Arity: len(a.Args)}
		if !slices.Contains(p.Inputs, in) {
			p.Inputs = append(p.Inputs, in)
			given = slices.AppendSeq(given, maps.Values(known[a.Predicate]))
		}
	}
	name := r.Head.Predicate
	r.Head.Predicate = "alone" // it may be in the body, whose facts are given
	p.Rules = []datalog.Rule{r}
	e, err := datalog.Compile(p, datalog.Options{Firings: firings})
	if err != nil {
		return nil, nil, err
	}
	if err := e.Insert(given...); err != nil {
		return nil, nil, err
	}
	budget := oneRule
	if firings { // as part of all the rules
		budget = allRules
	}
	if err := e.Step(context.Background(), budget, ""); err != nil {
		return nil, nil, err
	}
	for f := range e.Changes() {
		f.Predicate = name
		heads = append(heads, f)
	}
	for f := range e.Firings() {
		f.Head.Predicate = name
		how = append(how, fmt.Sprint(f.Head, f.Body, f.Not))
	}
	return
}

// settle gives the facts of a level: from none, each rule reads those of the previous
// turn, until nothing changes.
func (l level) settle(known facts) error {
	for range 200 {
		next := facts{}
		for _, r := range l.rules {
			heads, _, err := alone(r, known, false)
			if err != nil {
				return err
			}
			next.add(heads...)
		}
		same := true
		for _, p := range l.predicates {
			was, is := known[p.Predicate], next[p.Predicate]
			same = same && len(was) == len(is)
			for f := range is {
				_, ok := was[f]
				same = same && ok
			}
			known[p.Predicate] = is
		}
		if same {
			return nil
		}
	}
	return errors.New("a level does not settle")
}

func (l *large) rules() (all []datalog.Rule) {
	for _, level := range l.levels {
		all = append(all, level.rules...)
	}
	return
}

// run compares the engine with the rules taken alone, after each step. It gives how many
// were compared.
func (l *large) run() (steps int, err error) {
	defer func() { // for reduce to go on
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	p := datalog.Program{Inputs: slices.Clone(l.inputs), Rules: l.rules()}
	var outputs []string
	for _, level := range l.levels {
		for _, x := range level.predicates {
			if slices.ContainsFunc(level.rules, func(r datalog.Rule) bool { return r.Head.Predicate == x.Predicate }) {
				outputs = append(outputs, x.Predicate)
			} else { // its rules have been taken off by reduce
				p.Inputs = append(p.Inputs, x)
			}
		}
	}
	if outputs == nil {
		return 0, nil
	}
	e, err := datalog.Compile(p, datalog.Options{Firings: l.firings})
	if err != nil {
		return 0, fmt.Errorf("refused: %w", err)
	}
	given, held, fired := facts{}, map[string]bool{}, map[string]bool{}
	for i, c := range l.steps {
		given.add(c.insert...)
		for _, f := range c.remove {
			delete(given[f.Predicate], f.String())
		}
		if err := errors.Join(e.Insert(c.insert...), e.Delete(c.remove...)); err != nil {
			return i, err
		}
		known := maps.Clone(given)
		for _, level := range l.levels {
			if err := level.settle(known); errors.Is(err, dbsp.ErrBudget) {
				return i, nil // these facts are too many: the program is good up to here
			} else if err != nil {
				return i, err
			}
		}
		if err := e.Step(context.Background(), allRules, ""); errors.Is(err, dbsp.ErrBudget) {
			return i, nil // a rule may hold in millions of ways, when it is asked how
		} else if err != nil {
			return i, err
		}
		apply(e, held, fired)

		want := map[string]bool{}
		for _, name := range outputs {
			for f := range known[name] {
				want[f] = true
			}
		}
		if err := same("conclusions", held, want); err != nil {
			return i, fmt.Errorf("step %d: %w", i, err)
		}
		if !l.firings {
			continue
		}
		want = map[string]bool{}
		for i, r := range p.Rules {
			_, how, err := alone(r, known, true)
			if err != nil {
				return i, err
			}
			for _, h := range how {
				want[fmt.Sprint(i, " ", h)] = true
			}
		}
		if err := same("firings", fired, want); err != nil {
			return i, fmt.Errorf("step %d: %w", i, err)
		}
	}
	return len(l.steps), nil
}

// reduce takes off what the fault does not need: rules, then facts.
func (l *large) reduce() {
	fails := func(try large) bool {
		if _, err := try.run(); err == nil {
			return false
		}
		*l = try
		return true
	}
	for smaller := true; smaller; {
		smaller = false
		for i := len(l.steps) - 1; i > 0; i-- {
			try := *l
			try.steps = slices.Delete(slices.Clone(l.steps), i, i+1)
			smaller = fails(try) || smaller
		}
		for i := range l.levels {
			smaller = shrink(len(l.levels[i].rules), func(from, to int) bool {
				try := *l
				try.levels = slices.Clone(l.levels)
				try.levels[i].rules = slices.Delete(slices.Clone(l.levels[i].rules), from, to)
				return fails(try)
			}) || smaller
		}
		for i := range l.steps {
			smaller = shrink(len(l.steps[i].insert), func(from, to int) bool {
				try := *l
				try.steps = slices.Clone(l.steps)
				try.steps[i].insert = slices.Delete(slices.Clone(l.steps[i].insert), from, to)
				return fails(try)
			}) || smaller
		}
	}
}

// shrink takes parts off n things, large ones first. It goes backwards, for the places
// that are left to stay the same.
func shrink(n int, without func(from, to int) bool) (smaller bool) {
	for size := (n + 1) / 2; size > 0; size /= 2 {
		for to := n; to > 0; to -= size {
			if from := max(0, to-size); without(from, to) {
				n, smaller = n-(to-from), true
			}
		}
	}
	return
}

func (l *large) String() string {
	var s strings.Builder
	s.WriteString(Text(datalog.Program{Rules: l.rules()}))
	for i, c := range l.steps {
		fmt.Fprintf(&s, "step %d: +%v -%v\n", i, c.insert, c.remove)
	}
	return s.String()
}

// SeenLarge tells what ManyRules has met.
type SeenLarge struct{ Rules, Held, Conclusions, Loops, Rounds, Groups, Computed, Steps int }

// ManyRules draws up to 100 rules and changes from bytes, and runs them.
func ManyRules(data []byte) (SeenLarge, error) {
	h := fnv.New64a()
	_, _ = h.Write(data)
	s := &source{bytes: data[:min(len(data), MaxSize)], then: rand.New(rand.NewPCG(h.Sum64(), 1))} // #nosec G404 -- the same for the same bytes
	l, seen := s.large()
	n, err := l.run()
	if err != nil {
		l.reduce()
		_, err = l.run()
		return seen, fmt.Errorf("%w\n%v", err, l)
	}
	seen.Steps = n
	return seen, nil
}

func (s *source) large() (*large, SeenLarge) {
	var seen SeenLarge
	l := &large{firings: s.next(2) == 0}
	known := facts{}
	var first change
	for i := range 3 + s.next(4) {
		in := datalog.Relation{Predicate: fmt.Sprint("e", i), Arity: 1 + s.next(3)}
		l.inputs = append(l.inputs, in)
		for range 4 + s.next(12) {
			first.insert = append(first.insert, s.given(in))
		}
	}
	known.add(first.insert...)
	l.steps = []change{first}

	earlier, names := slices.Clone(l.inputs), 0
	for n := 1 + s.next(maxRules); seen.Rules < n; {
		level := level{}
		rounds := s.next(4) == 0
		// The facts grow with the rules, for the next ones to have what to read. What
		// follows is then computed again, as negations may take some back.
		grown := maps.Clone(known)
		add := func(at int) bool {
			if seen.Rules+len(level.rules) == maxRules {
				return false
			}
			r, ok := s.among(earlier, level.predicates, at, rounds, grown)
			if ok {
				level.rules = append(level.rules, r)
			}
			return ok
		}
		for range 1 + s.next(3) {
			names++
			at := len(level.predicates)
			level.predicates = append(level.predicates, datalog.Relation{Predicate: fmt.Sprint("d", names), Arity: 1 + s.next(3)})
			some := false
			for range 1 + s.next(4) {
				some = add(at) || some
			}
			if !some {
				level.predicates = level.predicates[:at]
			}
		}
		for at := range level.predicates { // the first ones may now read the last ones
			if s.next(2) == 0 {
				add(at)
			}
		}
		if len(level.rules) == 0 || level.settle(known) != nil {
			seen.Rules++ // for programs that find nothing to end
			for _, p := range level.predicates {
				delete(known, p.Predicate)
			}
			continue
		}
		for _, r := range level.rules {
			if heads, _, _ := alone(r, known, false); len(heads) > 0 {
				seen.Held++
				if r.Groups() {
					seen.Groups++
				}
				if r.Let != nil {
					seen.Computed++
				}
			}
			own := func(a datalog.Atom) bool {
				return slices.ContainsFunc(level.predicates, func(p datalog.Relation) bool { return p.Predicate == a.Predicate })
			}
			if slices.ContainsFunc(r.Body, own) {
				seen.Loops++
			}
			if slices.ContainsFunc(r.Not, own) {
				seen.Rounds++
			}
		}
		for _, p := range level.predicates {
			seen.Conclusions += len(known[p.Predicate])
		}
		seen.Rules += len(level.rules)
		l.levels = append(l.levels, level)
		earlier = append(earlier, level.predicates...)
	}
	seen.Rules = len(l.rules())

	for range 2 + s.next(3) {
		var c change
		for range 1 + s.next(6) {
			in := l.inputs[s.next(len(l.inputs))]
			if s.next(2) == 0 {
				c.insert = append(c.insert, s.given(in))
			} else if was := l.steps[0].insert; len(was) > 0 {
				c.remove = append(c.remove, was[s.next(len(was))])
			}
		}
		// The last word on a fact is to remove it, as in run
		c.insert = slices.DeleteFunc(c.insert, func(f datalog.Fact) bool {
			return slices.ContainsFunc(c.remove, func(r datalog.Fact) bool { return r.String() == f.String() })
		})
		l.steps = append(l.steps, c)
	}
	return l, seen
}

// given gives a fact. Its first value may be a round.
func (s *source) given(in datalog.Relation) datalog.Fact {
	f := datalog.Fact{Predicate: in.Predicate}
	for i := range in.Arity {
		f.Args = append(f.Args, s.value(i == 0))
	}
	return f
}

func (s *source) value(round bool) datalog.Value {
	switch n := s.next(20); {
	case round:
		return datalog.Number(int64(n % 5))
	case n < 14:
		return datalog.Number(int64(n))
	case n < 17:
		return datalog.Symbol(fmt.Sprint("n", n))
	default:
		return datalog.String(fmt.Sprint("s", n))
	}
}

// among draws a rule that concludes something from the facts that are known, and adds
// what it concludes. A few of the rules conclude nothing.
func (s *source) among(earlier, own []datalog.Relation, at int, rounds bool, known facts) (datalog.Rule, bool) {
	empty := s.next(10) == 0
	for range 12 {
		r := s.wide(earlier, own, at, rounds)
		heads, _, err := alone(r, known, false)
		if err != nil || len(heads) > maxFacts || len(heads) == 0 && !empty {
			continue
		}
		known[own[at].Predicate] = maps.Clone(known[own[at].Predicate])
		if known.add(heads...) == 0 && !empty {
			continue
		}
		return r, true
	}
	return datalog.Rule{}, false
}

// wide draws a rule on earlier predicates, and on those of its own level, of which it
// concludes the one at this place. With rounds, it reads the ones before at the same
// round, or any at an earlier one.
func (s *source) wide(earlier, own []datalog.Relation, at int, rounds bool) (r datalog.Rule) {
	head := own[at]
	known := map[string]bool{}
	variable := func() datalog.Term {
		v := string("ABCDE"[s.next(5)])
		known[v] = true
		return datalog.Var(v)
	}
	bound := func() datalog.Term {
		all := slices.Sorted(maps.Keys(known))
		if len(all) == 0 || s.next(10) == 0 {
			return datalog.Const(s.value(false))
		}
		return datalog.Var(all[s.next(len(all))])
	}
	atom := func(p datalog.Relation, first *datalog.Term, next func() datalog.Term) datalog.Atom {
		a := datalog.Atom{Predicate: p.Predicate}
		for i := range p.Arity {
			switch n := s.next(12); {
			case i == 0 && first != nil:
				a.Args = append(a.Args, *first)
			case n == 0:
				a.Args = append(a.Args, datalog.Var(datalog.Any))
			case n == 1:
				a.Args = append(a.Args, datalog.Const(s.value(i == 0)))
			default:
				a.Args = append(a.Args, next())
			}
		}
		return a
	}
	j, k := datalog.Var("J"), datalog.Var("K")
	// The one that is drawn is often a recent one, for programs to be deep
	recent := func(all []datalog.Relation) datalog.Relation {
		if n := len(all); n > 6 && s.next(2) == 0 {
			all = all[n-6:]
		}
		return all[s.next(len(all))]
	}
	grouped := !rounds && s.next(6) == 0 // and then only reads what is earlier
	inOwn := func(next func() datalog.Term) datalog.Atom {
		i := s.next(len(own))
		if !rounds {
			return atom(own[i], nil, next)
		}
		if i < at && s.next(2) == 0 {
			return atom(own[i], &k, next)
		}
		if before := (datalog.Condition{Left: j, Op: datalog.Less, Right: k}); !known["J"] {
			known["J"] = true
			r.Body = append(r.Body, datalog.Atom{Predicate: earlier[0].Predicate, Args: slices.Concat([]datalog.Term{j}, anys(earlier[0].Arity-1))})
			r.Where = append(r.Where, before)
		}
		return atom(own[i], &j, next)
	}

	if rounds {
		known["K"] = true
		r.Body = append(r.Body, atom(recent(earlier), &k, variable))
	}
	for range 1 + s.next(3) {
		if !grouped && s.next(3) == 0 {
			r.Body = append(r.Body, inOwn(variable))
		} else {
			r.Body = append(r.Body, atom(recent(earlier), nil, variable))
		}
	}
	for range max(0, s.next(4)-1) {
		if rounds && s.next(2) == 0 {
			r.Not = append(r.Not, inOwn(bound))
		} else {
			r.Not = append(r.Not, atom(recent(earlier), nil, bound))
		}
	}
	if s.next(3) == 0 {
		r.Where = append(r.Where, datalog.Condition{Left: bound(), Op: ops[1+s.next(5)], Right: bound()})
	}
	if s.next(6) == 0 {
		s.operation(&r, known, bound)
	}
	r.Head = datalog.Atom{Predicate: head.Predicate}
	if grouped {
		s.group(&r, head.Arity, known, bound)
		return r
	}
	for i := range head.Arity {
		if i == 0 && rounds {
			r.Head.Args = append(r.Head.Args, k)
		} else {
			r.Head.Args = append(r.Head.Args, bound())
		}
	}
	return r
}

func anys(n int) []datalog.Term { return slices.Repeat([]datalog.Term{datalog.Var(datalog.Any)}, n) }
