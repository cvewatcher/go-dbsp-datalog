package datalog

import (
	"fmt"
	"slices"

	"github.com/cvewatcher/go-dbsp"
)

// place is where rules are compiled: a loop, or what is outside of loops. In a place,
// the rules that read a relation in the same way share its memory.
type place[F, B words] struct {
	symbols   *symbols
	parts     *parts
	always    *dbsp.Stream[F]
	relations map[string]*dbsp.Stream[F]
	matching  map[string]*dbsp.Stream[F]
	indexes   map[indexed[F]]*dbsp.Index[F, F]
	groups    map[int]*dbsp.Stream[B] // results of the rules with an aggregate, by their index
}

type indexed[F words] struct {
	facts *dbsp.Stream[F]
	by    string
}

func newPlace[F, B words](s *symbols, parts *parts, always *dbsp.Stream[F], relations map[string]*dbsp.Stream[F]) *place[F, B] {
	return &place[F, B]{s, parts, always, relations, map[string]*dbsp.Stream[F]{}, map[indexed[F]]*dbsp.Index[F, F]{}, map[int]*dbsp.Stream[B]{}}
}

// union gives what the rules conclude on a predicate. A fact weighs as many times as
// it is concluded.
func (p *place[F, B]) union(c *checked, l cluster, predicate string) *dbsp.Stream[F] {
	var all []*dbsp.Stream[F]
	for _, i := range l.rules {
		if r := c.run[i]; r.Head.Predicate == predicate {
			p.parts.rule(r)
			at := positions(r)
			head := p.fields(r.Head.Args, at)
			holds := p.groups[i]
			if r.group == nil {
				holds = p.body(r, at, r.Head.Args)
			}
			all = append(all, dbsp.Map(holds, func(b B) (f F) {
				for i, x := range head {
					f[i] = value(x, b)
				}
				return
			}))
		}
	}
	p.parts.predicate(predicate)
	return dbsp.Plus(all[0], all[1:]...)
}

// once tells whether the rules of a cluster cannot conclude a fact in two ways. There is
// then no need to remember in how many ways it is concluded, which saves a memory of all
// the facts of the predicate.
//
// A rule concludes a fact in a single way when this fact has all the variables of its
// body. Two rules never conclude the same one when they give different constants to an
// argument.
func once(c *checked, l cluster) bool {
	for i, n := range l.rules {
		r := c.run[n]
		from := Rule{Body: r.Body}.Variables() // which decide on the results of Let
		if r.group != nil {
			from = nil // a result by group
			for _, t := range r.group.by {
				from = append(from, t.Variable)
			}
		}
		for _, a := range r.Body {
			if slices.ContainsFunc(a.Args, Term.isAny) {
				return false
			}
		}
		for _, v := range from {
			if v != "" && !slices.Contains(r.Head.Args, Var(v)) {
				return false
			}
		}
		for _, m := range l.rules[:i] {
			if !apart(r.Head, c.run[m].Head) {
				return false
			}
		}
	}
	return true
}

// apart tells whether two atoms of a predicate have different constants somewhere.
func apart(a, b Atom) bool {
	for i, x := range a.Args {
		if y := b.Args[i]; x.Variable == "" && y.Variable == "" && x != y {
			return true
		}
	}
	return false
}

// aggregate prepares the results of the rules of a cluster that have an aggregate. No loop
// may contain them, thus this comes before the one of the cluster.
func (p *place[F, B]) aggregate(c *checked, l cluster) {
	for _, i := range l.rules {
		if r := c.run[i]; r.group != nil {
			p.parts.rule(r)
			p.groups[i] = p.reduce(r, p.instances(r))
		}
	}
}

// reduce gives the results of the groups of these values.
func (p *place[F, B]) reduce(r clean, instances *dbsp.Stream[B]) *dbsp.Stream[B] {
	at := positions(r)
	by := only[B](variables(r.group.by, at))
	var of []Term
	for _, x := range r.group.results {
		of = append(of, x.of)
	}
	fields := p.fields(of, at)
	// What the results do not read is dropped first: a value that is there a thousand
	// times is then a single record of weight 1000, and a change does not go through all
	// of its group again
	read := dbsp.Map(instances, only[B](variables(slices.Concat(r.group.by, of), at)))
	groups := dbsp.Reduce(read, by, func(rows dbsp.ZSet[B]) (results B, ok bool, err error) {
		for i, x := range r.group.results {
			v, ok := x.op.reduce(func(yield func(Value, int64) bool) {
				for b, times := range rows {
					if !yield(p.symbols.value(value(fields[i], b)), times) {
						return
					}
				}
			})
			if !ok {
				return results, false, nil
			}
			results[at[x.variable]] = p.symbols.of(v)
		}
		return results, true, nil
	})
	return dbsp.Map(groups, func(g dbsp.Group[B, B]) B { return both(g.Key, g.Result) })
}

// only keeps some variables of a binding.
func only[B words](keep set) func(B) B {
	return func(b B) B {
		for i := range len(b) {
			if keep>>i&1 == 0 {
				b[i] = 0
			}
		}
		return b
	}
}

// both completes a binding with another one.
func both[B words](a, b B) B {
	for i := range len(a) {
		if a[i] == 0 {
			a[i] = b[i]
		}
	}
	return a
}

// firings gives the values of the variables for which the rule holds. With an aggregate,
// they are those of each instance, with the results of its group.
func (p *place[F, B]) firings(r clean) *dbsp.Stream[B] {
	s := p.instances(r)
	if r.group == nil {
		return s
	}
	by := only[B](variables(r.group.by, positions(r)))
	return dbsp.Join(s, p.reduce(r, s), by, by, both[B])
}

// instances gives the values of the variables for which the body of the rule holds, each
// once.
func (p *place[F, B]) instances(r clean) *dbsp.Stream[B] {
	var all []Term
	for _, v := range r.Variables() {
		all = append(all, Var(v))
	}
	s := p.body(r, positions(r), all)
	for _, a := range r.Body {
		if slices.ContainsFunc(a.Args, Term.isAny) {
			return dbsp.Distinct(s) // facts that only differ there give the same values
		}
	}
	return s
}

// positions gives the place of each variable in a binding.
func positions(r clean) map[string]int {
	at := map[string]int{}
	for i, v := range r.all() {
		at[v] = i
	}
	return at
}

// field is an argument: the place of a variable in a binding, or a constant.
type field struct {
	variable int // -1 for a constant, and -2 for Any
	constant uint32
}

func (p *place[F, B]) fields(args []Term, at map[string]int) []field {
	all := make([]field, len(args))
	for i, t := range args {
		switch {
		case t.isAny():
			all[i] = field{variable: -2}
		case t.Variable == "":
			all[i] = field{variable: -1, constant: p.symbols.of(t.Constant)}
		default:
			all[i] = field{variable: at[t.Variable]}
		}
	}
	return all
}

func value[B words](x field, b B) uint32 {
	if x.variable < 0 {
		return x.constant
	}
	return b[x.variable]
}

// body gives the bindings for which the body of the rule holds, with the variables of
// keep. A join erases those that nothing reads after it, for bindings that only differ
// there to become one.
func (p *place[F, B]) body(r clean, at map[string]int, keep []Term) *dbsp.Stream[B] {
	atoms, not, where, let := slices.Clone(r.Body), slices.Clone(r.Not), slices.Clone(r.Where), slices.Clone(r.Let)
	var known set
	needed := func() set {
		s := variables(keep, at)
		for _, a := range slices.Concat(atoms, not) {
			s |= variables(a.Args, at)
		}
		for _, w := range where {
			s |= variables([]Term{w.Left, w.Right}, at)
		}
		for _, l := range let {
			s |= variables([]Term{l.Result, l.Left, l.Right}, at)
		}
		return s
	}

	// The first atom is not read as bindings when a join comes next: relations then
	// meet by their shared indexes.
	var first *Atom
	var s *dbsp.Stream[B]
	if len(atoms) == 0 {
		s = dbsp.Map(p.always, func(F) (b B) { return })
	} else {
		first, atoms = &atoms[0], atoms[1:]
		known = variables(first.Args, at)
	}
	bindings := func(live set) *dbsp.Stream[B] {
		if s == nil {
			s = dbsp.Map(p.match(*first), read[F, B](p.fields(first.Args, at), live))
		}
		return s
	}

	for {
		for i := 0; i < len(let); {
			l := let[i]
			if !known.has(variables([]Term{l.Left, l.Right}, at)) {
				i++
				continue
			}
			s = bindings(needed())
			let = slices.Delete(let, i, i+1)
			s = p.compute(s, l, known, at)
			known |= variables([]Term{l.Result}, at)
			i = 0 // the others may wait for this result
		}
		for i := 0; i < len(where); {
			w := where[i]
			if !known.has(variables([]Term{w.Left, w.Right}, at)) {
				i++
				continue
			}
			s = bindings(needed())
			where = slices.Delete(where, i, i+1)
			s = p.filter(s, w, at)
		}
		for i := 0; i < len(not); {
			a := not[i]
			if !known.has(variables(a.Args, at)) {
				i++
				continue
			}
			s = bindings(needed())
			not = slices.Delete(not, i, i+1)
			s = p.without(s, a, at)
		}
		if len(atoms) == 0 {
			return bindings(needed())
		}

		i := closest(atoms, known, at)
		next := atoms[i]
		atoms = slices.Delete(atoms, i, i+1)
		s = p.join(first, s, next, known, needed(), at)
		known |= variables(next.Args, at)
	}
}

// set is one of variables, by their places.
type set uint32

func (s set) has(o set) bool { return s&o == o }

func variables(args []Term, at map[string]int) (s set) {
	for _, t := range args {
		if i, ok := at[t.Variable]; ok {
			s |= 1 << i
		}
	}
	return
}

// closest gives the atom that has the most arguments known, and the first of these.
func closest(atoms []Atom, known set, at map[string]int) int {
	best, most := 0, -1
	for i, a := range atoms {
		n := 0
		for _, t := range a.Args {
			if !t.isAny() && known.has(variables([]Term{t}, at)) {
				n++
			}
		}
		if n > most {
			best, most = i, n
		}
	}
	return best
}

// match gives the facts that agree with the constants of the atom, and with its
// variables that are there several times.
func (p *place[F, B]) match(a Atom) *dbsp.Stream[F] {
	type constraint struct {
		at, same int // same is another argument, or -1
		constant uint32
	}
	var all []constraint
	for i, t := range a.Args {
		if t.Variable == "" {
			all = append(all, constraint{i, -1, p.symbols.of(t.Constant)})
		} else if j := slices.Index(a.Args, t); j < i && !t.isAny() {
			all = append(all, constraint{i, j, 0})
		}
	}
	relation := p.relations[a.Predicate]
	if all == nil {
		return relation
	}
	id := fmt.Sprint(a.Predicate, all)
	if p.matching[id] == nil {
		defer p.parts.predicate(a.Predicate)()
		p.matching[id] = dbsp.Filter(relation, func(f F) bool {
			for _, c := range all {
				if c.same >= 0 && f[c.at] != f[c.same] || c.same < 0 && f[c.at] != c.constant {
					return false
				}
			}
			return true
		})
	}
	return p.matching[id]
}

// index gives the facts of match by some of their arguments.
func (p *place[F, B]) index(a Atom, by []int) *dbsp.Index[F, F] {
	facts := p.match(a)
	id := indexed[F]{facts, fmt.Sprint(by)}
	if p.indexes[id] == nil {
		p.indexes[id] = dbsp.IndexBy(facts, pick[F, F](by))
	}
	return p.indexes[id]
}

// pick makes a key of some values of an array.
func pick[F, A words](from []int) func(A) F {
	return func(a A) (k F) {
		for i, j := range from {
			k[i] = a[j]
		}
		return
	}
}

// read makes a binding of a fact, with the variables of live.
func read[F, B words](args []field, live set) func(F) B {
	return func(f F) (b B) {
		for i, x := range args {
			if x.variable >= 0 && live>>x.variable&1 == 1 {
				b[x.variable] = f[i]
			}
		}
		return
	}
}

// join extends the bindings s, or those of the fact first when s is nil, with the
// facts of next.
func (p *place[F, B]) join(
	first *Atom, s *dbsp.Stream[B], next Atom, known, live set, at map[string]int,
) *dbsp.Stream[B] {
	var shared, right []int // the variables of the key, and the arguments of next they are
	for i, t := range next.Args {
		v, ok := at[t.Variable]
		if ok && known>>v&1 == 1 && !slices.Contains(shared, v) {
			shared, right = append(shared, v), append(right, i)
		}
	}
	extend := read[F, B](p.fields(next.Args, at), live)
	merge := func(b B, f F) B {
		n := extend(f)
		for i := range len(b) {
			if x := n[i]; x != 0 {
				b[i] = x
			} else if live>>i&1 == 0 {
				b[i] = 0
			}
		}
		return b
	}
	if s != nil {
		return dbsp.JoinIndexed(dbsp.IndexBy(s, pick[F, B](shared)), p.index(next, right), merge)
	}
	var left []int
	for _, v := range shared {
		left = append(left, slices.IndexFunc(first.Args, func(t Term) bool {
			i, ok := at[t.Variable]
			return ok && i == v
		}))
	}
	start := read[F, B](p.fields(first.Args, at), live)
	return dbsp.JoinIndexed(p.index(*first, left), p.index(next, right), func(f, g F) B { return merge(start(f), g) })
}

// filter keeps the bindings that meet the condition.
func (p *place[F, B]) filter(s *dbsp.Stream[B], w Condition, at map[string]int) *dbsp.Stream[B] {
	x := p.fields([]Term{w.Left, w.Right}, at)
	if w.Op == Different {
		return dbsp.Filter(s, func(b B) bool { return value(x[0], b) != value(x[1], b) })
	}
	return dbsp.Filter(s, func(b B) bool {
		return w.Op.holds(p.symbols.value(value(x[0], b)).Compare(p.symbols.value(value(x[1], b))))
	})
}

// compute gives its result to a variable. If it is known already, this is a condition.
func (p *place[F, B]) compute(s *dbsp.Stream[B], l Let, known set, at map[string]int) *dbsp.Stream[B] {
	x := p.fields([]Term{l.Result, l.Left, l.Right}, at)
	sets := l.Result.Variable != "" && !known.has(variables([]Term{l.Result}, at))
	one := make([]B, 1)
	return dbsp.FlatMap(s, func(b B) []B {
		v, ok := l.Op.of(p.symbols.value(value(x[1], b)), p.symbols.value(value(x[2], b)))
		if !ok {
			return nil
		}
		if n := p.symbols.of(v); sets {
			b[x[0].variable] = n
		} else if n != value(x[0], b) {
			return nil
		}
		one[0] = b
		return one
	})
}

// without keeps the bindings for which the atom does not hold.
func (p *place[F, B]) without(s *dbsp.Stream[B], a Atom, at map[string]int) *dbsp.Stream[B] {
	var args []field
	var places []int
	for i, x := range p.fields(a.Args, at) {
		if x.variable != -2 {
			args, places = append(args, x), append(places, i)
		}
	}
	key := func(b B) (k F) {
		for i, x := range args {
			k[i] = value(x, b)
		}
		return
	}
	denied := dbsp.JoinIndexed(dbsp.IndexBy(s, key), p.present(a, places), func(b B, _ F) B {
		return b
	})
	return dbsp.Plus(s, dbsp.Negate(denied))
}

// present gives the facts of a predicate by some of their arguments, each value of these
// being there once. Negations share it, and joins too when these are all the arguments.
func (p *place[F, B]) present(a Atom, places []int) *dbsp.Index[F, F] {
	facts := p.relations[a.Predicate]
	id := indexed[F]{facts, fmt.Sprint(places)}
	if len(places) < len(a.Args) {
		id.by = "present " + id.by
	}
	if p.indexes[id] == nil {
		key := pick[F, F](places)
		if len(places) < len(a.Args) { // several facts may have the same values
			defer p.parts.predicate(a.Predicate)()
			facts, key = dbsp.Distinct(dbsp.Map(facts, key)), func(f F) F { return f }
		}
		p.indexes[id] = dbsp.IndexBy(facts, key)
	}
	return p.indexes[id]
}
