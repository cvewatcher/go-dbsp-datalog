package datalog

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// cluster is a set of predicates that depend on each other, and the rules that
// conclude them.
type cluster struct {
	predicates []string
	rules      []int
	recursive  bool
	negates    bool // depends on its own negation
}

func (c cluster) has(predicate string) bool {
	return slices.Contains(c.predicates, predicate)
}

func (c cluster) reads(a Atom) bool {
	return c.has(a.Predicate)
}

// levels orders the clusters such that each one comes after those it reads.
func levels(rules []clean) ([]cluster, error) {
	reads := map[string][]string{}
	by := map[string][]int{}
	for i, r := range rules {
		h := r.Head.Predicate
		by[h] = append(by[h], i)
		for _, a := range slices.Concat(r.Body, r.Not) {
			reads[h] = append(reads[h], a.Predicate)
		}
	}

	var all []cluster
	for _, predicates := range components(slices.Sorted(maps.Keys(by)), reads) {
		if by[predicates[0]] == nil { // an input
			continue
		}
		c := cluster{predicates: predicates}
		for _, p := range predicates {
			c.rules = append(c.rules, by[p]...)
		}
		slices.Sort(c.rules)
		for _, i := range c.rules {
			if rules[i].group != nil && slices.ContainsFunc(slices.Concat(rules[i].Body, rules[i].Not), c.reads) {
				return nil, fmt.Errorf("%s depends on itself through an aggregate: %v", rules[i].Head.Predicate, rules[i])
			}
			for _, a := range rules[i].Body {
				c.recursive = c.recursive || c.has(a.Predicate)
			}
			for _, a := range rules[i].Not {
				c.negates = c.negates || c.has(a.Predicate)
			}
		}
		c.recursive = c.recursive || c.negates
		all = append(all, c)
	}
	return all, nil
}

// components gives the strongly connected ones, by the algorithm of Tarjan (1972).
// A component comes after those that it reaches. In a component, each node but the
// first is read by one that comes before it.
func components(nodes []string, next map[string][]string) (all [][]string) {
	index, low := map[string]int{}, map[string]int{}
	var stack []string
	var visit func(string)
	visit = func(n string) {
		index[n], low[n] = len(index)+1, len(index)+1
		stack = append(stack, n)
		for _, m := range next[n] {
			if index[m] == 0 {
				visit(m)
				low[n] = min(low[n], low[m])
			} else if slices.Contains(stack, m) {
				low[n] = min(low[n], index[m])
			}
		}
		if low[n] == index[n] {
			at := slices.Index(stack, n)
			all = append(all, slices.Clone(stack[at:]))
			stack = stack[:at]
		}
	}
	for _, n := range nodes {
		if index[n] == 0 {
			visit(n)
		}
	}
	return
}

// rounds accepts a cluster that negates itself when one argument of each predicate
// is a round, e.g. the steps of an attacker:
//
//   - a rule reads its own cluster at the round of its head, or at an earlier one,
//     which it has to say (J < K, or K = J + 1);
//   - at a given round, no predicate depends on itself, even without negation.
//
// This is close to the XY-stratification of LDL++ (F. Arni et al., 2002,
// https://arxiv.org/abs/cs/0202001), which looks at a round and the one before it.
//
// A fact then only depends on facts that are before it, by round then by predicate.
// This order has no infinite descent: rounds are in finite number, or the step spends its
// budget. The loop of the circuit settles on these facts one after the other, and what it
// wrongly held before leaves. In a cycle within a round, it could go on by itself.
func rounds(c cluster, rules []clean) error {
	if _, ok := chooseRounds(c, rules, sameRound); ok {
		return nil
	}
	cycle := "no cycle within a round"
	if _, ok := chooseRounds(c, rules, stratifiedWithin); ok {
		cycle += ", unless Options.Rounds bounds them"
	}
	return fmt.Errorf("%s depends on its own negation: this needs an argument that is a round, that grows "+
		"from the body to the head (J < K, or K = J + 1) or stays, and %s", strings.Join(c.predicates, ", "), cycle)
}

// chooseRounds finds which argument of each predicate is a round, such that no rule reads
// a later one, and that what happens within a round is accepted.
func chooseRounds(c cluster, rules []clean, within func(cluster, []clean, map[string]int) bool) (map[string]int, bool) {
	round := map[string]int{}
	// Predicates are taken such that each has a neighbor whose round is chosen, so that
	// a wrong choice shows at once.
	var try func(left []string) bool
	try = func(left []string) bool {
		if len(left) == 0 {
			return within(c, rules, round)
		}
		for i := range arityOf(left[0], c, rules) {
			round[left[0]] = i
			if !later(c, rules, round) && try(left[1:]) {
				return true
			}
		}
		delete(round, left[0])
		return false
	}
	return round, try(c.predicates)
}

func arityOf(predicate string, c cluster, rules []clean) int {
	for _, i := range c.rules {
		if rules[i].Head.Predicate == predicate {
			return len(rules[i].Head.Args)
		}
	}
	return 0
}

// later tells whether a rule reads a round that may come after the one of its head,
// among the predicates whose round is chosen.
func later(c cluster, rules []clean, round map[string]int) bool {
	for _, i := range c.rules {
		r := rules[i]
		h, ok := round[r.Head.Predicate]
		if !ok {
			continue
		}
		for _, a := range slices.Concat(r.Body, r.Not) {
			b, ok := round[a.Predicate]
			if ok && a.Args[b] != r.Head.Args[h] && !before(r, a.Args[b], r.Head.Args[h]) {
				return true
			}
		}
	}
	return false
}

// before tells whether the rule says that a is less than b.
func before(r clean, a, b Term) bool {
	if a.Variable == "" && b.Variable == "" {
		return a.Constant.Compare(b.Constant) < 0
	}
	positive := func(t Term) bool { return t.Variable == "" && t.Constant.number > 0 }
	for _, l := range r.Let {
		if l.Op == Sum && l.Result == b && (l.Left == a && positive(l.Right) || l.Right == a && positive(l.Left)) ||
			l.Op == Difference && l.Result == a && l.Left == b && positive(l.Right) {
			return true
		}
	}
	return slices.Contains(r.Where, Condition{a, Less, b}) || slices.Contains(r.Where, Condition{b, Greater, a})
}

// sameRound tells whether nothing depends on itself within a round.
func sameRound(c cluster, rules []clean, round map[string]int) bool {
	next := map[string][]string{}
	for _, i := range c.rules {
		r := rules[i]
		h := r.Head.Predicate
		for _, a := range slices.Concat(r.Body, r.Not) {
			if c.has(a.Predicate) && a.Args[round[a.Predicate]] == r.Head.Args[round[h]] {
				next[h] = append(next[h], a.Predicate)
				if a.Predicate == h {
					return false
				}
			}
		}
	}
	return len(components(c.predicates, next)) == len(c.predicates)
}

// stratifiedWithin tells whether nothing depends on its own negation within a round.
func stratifiedWithin(c cluster, rules []clean, round map[string]int) bool {
	next := map[string][]string{}
	same := func(r clean, a Atom) bool {
		return c.reads(a) && a.Args[round[a.Predicate]] == r.Head.Args[round[r.Head.Predicate]]
	}
	for _, i := range c.rules {
		r := rules[i]
		for _, a := range slices.Concat(r.Body, r.Not) {
			if same(r, a) {
				next[r.Head.Predicate] = append(next[r.Head.Predicate], a.Predicate)
			}
		}
	}
	part := map[string]int{}
	for i, all := range components(c.predicates, next) {
		for _, p := range all {
			part[p] = i
		}
	}
	for _, i := range c.rules {
		for _, a := range rules[i].Not {
			if same(rules[i], a) && part[a.Predicate] == part[rules[i].Head.Predicate] {
				return false
			}
		}
	}
	return true
}
