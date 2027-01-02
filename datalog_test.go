package datalog_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rhizophora/go-dbsp"
	datalog "github.com/rhizophora/go-dbsp-datalog"
)

// parse gives a program, whose inputs are as in "runs/2 answered/2".
func parse(t *testing.T, inputs, rules string) (p datalog.Program) {
	t.Helper()
	for _, in := range strings.Fields(inputs) {
		name, arity, _ := strings.Cut(in, "/")
		n, err := strconv.Atoi(arity)
		require.NoError(t, err)
		p.Inputs = append(p.Inputs, datalog.Relation{Predicate: name, Arity: n})
	}
	var err error
	p.Rules, err = datalog.Parse(rules)
	require.NoError(t, err)
	return
}

func compile(t *testing.T, inputs, rules string, o datalog.Options) *datalog.Engine {
	t.Helper()
	e, err := datalog.Compile(parse(t, inputs, rules), o)
	require.NoError(t, err)
	return e
}

func facts(t *testing.T, texts ...string) (all []datalog.Fact) {
	t.Helper()
	for _, text := range texts {
		f, err := datalog.ParseFact(text)
		require.NoError(t, err)
		all = append(all, f)
	}
	return
}

// step gives the changes, e.g. +p(1), in order.
func step(t *testing.T, e *datalog.Engine) string {
	t.Helper()
	require.NoError(t, e.Step(t.Context(), 1_000_000, ""))
	var all []string
	for f, added := range e.Changes() {
		sign := "-"
		if added {
			sign = "+"
		}
		all = append(all, sign+f.String())
	}
	slices.Sort(all)
	return strings.Join(all, " ")
}

func Test_U_Rules(t *testing.T) {
	const inputs = "a/1 b/2 c/3"
	var tests = map[string]struct{ rules, facts, want string }{
		"copy": {
			rules: "p(X) :- a(X).",
			facts: "a(1)",
			want:  "+p(1)",
		},
		"fact in the program": {
			rules: "p(1). q(X) :- p(X).",
			want:  "+p(1) +q(1)",
		},
		"constants": {
			rules: `p(X, "x") :- b(X, n).`,
			facts: `b(1, n) b(2, "n")`,
			want:  `+p(1, "x")`,
		},
		"repeated variable": {
			rules: "p(X) :- b(X, X).",
			facts: "b(1,1) b(1,2)",
			want:  "+p(1)",
		},
		"repeated variable in a join": {
			rules: "p(X) :- a(X), c(X, Y, Y).",
			facts: "a(1) a(2) c(1,3,3) c(2,3,4)",
			want:  "+p(1)",
		},
		"any": {
			rules: "p(X) :- b(X, _), c(_, X, _).",
			facts: "b(1,2) b(1,3) c(4,1,5) c(6,1,7)",
			want:  "+p(1)",
		},
		"negation of any": {
			rules: "p(X) :- a(X), !b(X, _).",
			facts: "a(1) a(2) b(1,9)",
			want:  "+p(2)",
		},
		"negation of a repeated variable": {
			rules: "p(X) :- a(X), !b(X, X).",
			facts: "a(1) a(2) b(1,2) b(2,2)",
			want:  "+p(1)",
		},
		"negation of a constant": {
			rules: "p(X) :- a(X), !b(X, 7).",
			facts: "a(1) a(2) b(1,7) b(2,8)",
			want:  "+p(2)",
		},
		"no body": {
			rules: "p(1) :- !a(1). q(1) :- !a(2).",
			facts: "a(1)",
			want:  "+q(1)",
		},
		"product": {
			rules: "p(X, Y) :- a(X), b(Y, _).",
			facts: "a(1) a(2) b(3,0)",
			want:  "+p(1, 3) +p(2, 3)",
		},
		"different": {
			rules: "p(X, Y) :- a(X), a(Y), X != Y.",
			facts: "a(1) a(2)",
			want:  "+p(1, 2) +p(2, 1)",
		},
		"order of numbers": {
			rules: "p(X) :- a(X), X < 10, X >= -2.",
			facts: "a(9) a(10) a(-2) a(-3)",
			want:  "+p(-2) +p(9)",
		},
		"order of kinds": {
			rules: `p(X) :- a(X), 5 < X, X < "s".`,
			facts: `a(5) a(6) a(n) a("a") a("s")`,
			want:  `+p("a") +p(6) +p(n)`,
		},
		"equalities": {
			rules: "p(Y, Z) :- a(X), Y = X, Z = Y, X = W, W = 3.",
			facts: "a(3) a(4)",
			want:  "+p(3, 3)",
		},
		"keys in another order": {
			rules: "p(X, Y) :- b(X, Y), b(Y, X).",
			facts: "b(1,2) b(2,1) b(3,1)",
			want:  "+p(1, 2) +p(2, 1)",
		},
		"recursion": {
			rules: "p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), b(Y, Z).",
			facts: "b(1,2) b(2,1)",
			want:  "+p(1, 1) +p(1, 2) +p(2, 1) +p(2, 2)",
		},
		"recursion on both sides": {
			rules: "p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), p(Y, Z).",
			facts: "b(1,2) b(2,3) b(3,4)",
			want:  "+p(1, 2) +p(1, 3) +p(1, 4) +p(2, 3) +p(2, 4) +p(3, 4)",
		},
		"two predicates that need each other": {
			rules: "p(X) :- a(X). p(Y) :- q(X), b(X, Y). q(X) :- p(X), X != 9.",
			facts: "a(1) b(1,9) b(9,2)",
			want:  "+p(1) +p(9) +q(1)",
		},
		"no support of its own": {
			rules: "p(X) :- q(X). q(X) :- p(X). r(X) :- a(X), !p(X).",
			facts: "a(1)",
			want:  "+r(1)",
		},
		"five arguments": {
			rules: "p(X, Y, Z, X, Y) :- c(X, Y, Z). q(X) :- p(X, _, _, _, X).",
			facts: "c(1,1,2) c(1,2,2)",
			want:  "+p(1, 1, 2, 1, 1) +p(1, 2, 2, 1, 2) +q(1)",
		},
		"arithmetic": {
			rules: "p(S, D, M, Q, R) :- b(X, Y), S = X + Y, D = X - Y, M = X * Y, Q = X / Y, R = X mod Y.",
			facts: "b(-7,2)",
			want:  "+p(-5, -9, -14, -3, -1)",
		},
		"arithmetic without result": {
			rules: `p(Z) :- b(X, Y), Z = X / Y.`,
			facts: `b(1,0) b(n,2) b(2,"2") b(-9223372036854775808,-1) b(8,2)`,
			want:  "+p(4)",
		},
		"arithmetic beyond 64 bits": {
			rules: `p(1) :- b(X, Y), Z = X + Y. p(2) :- b(X, Y), Z = X * Y. p(3) :- b(X, Y), Z = X - Y.`,
			facts: `b(9223372036854775807,9223372036854775807)`,
			want:  "+p(3)",
		},
		"arithmetic that depends on another, in any order": {
			rules: "p(Z) :- a(X), Z = Y * 2, Y = X + 1.",
			facts: "a(1)",
			want:  "+p(4)",
		},
		"arithmetic as a condition": {
			rules: "p(X, Y) :- b(X, Y), Y = X * X. q(X) :- b(X, _), 4 = X + 1.",
			facts: "b(3,9) b(2,5)",
			want:  "+p(3, 9) +q(3)",
		},
		"arithmetic as a key": {
			rules: "p(X, Y) :- a(X), Z = X + 1, b(Z, Y).",
			facts: "a(1) a(2) b(2,n)",
			want:  "+p(1, n)",
		},
		"arithmetic in a negation": {
			rules: "p(X) :- a(X), Z = X + 1, !a(Z).",
			facts: "a(1) a(2)",
			want:  "+p(2)",
		},
		"arithmetic in a recursion": {
			rules: "p(X) :- a(X). p(Y) :- p(X), Y = X - 1, Y >= 0.",
			facts: "a(2)",
			want:  "+p(0) +p(1) +p(2)",
		},
		"groups": {
			rules: "p(X, count(), sum(Y), min(Y), max(Y)) :- b(X, Y).",
			facts: "b(1,5) b(1,-2) b(1,5) b(2,3)",
			want:  "+p(1, 2, 3, -2, 5) +p(2, 1, 3, 3, 3)",
		},
		"a single group": {
			rules: "p(count()) :- a(X).",
			facts: "a(1) a(2)",
			want:  "+p(2)",
		},
		"the same value several times in a group": {
			rules: "p(X, sum(Z)) :- c(X, Y, Z).",
			facts: "c(1,1,5) c(1,2,5)",
			want:  "+p(1, 10)",
		},
		"a total of what is not a number": {
			rules: "p(X, sum(Y)) :- b(X, Y).",
			facts: "b(1,2) b(1,n) b(2,2)",
			want:  "+p(2, 2)",
		},
		"a total whose parts are beyond 64 bits": {
			rules: "p(sum(X)) :- a(X).",
			facts: "a(9223372036854775807) a(1) a(-3)",
			want:  "+p(9223372036854775805)",
		},
		"the least and the greatest of any kind": {
			rules: "p(min(X), max(X)) :- a(X).",
			facts: `a(3) a(n) a("a")`,
			want:  `+p(3, "a")`,
		},
		"a condition on a group": {
			rules: "n(X, count()) :- b(X, Y). p(X) :- n(X, N), N >= 2.",
			facts: "b(1,1) b(1,2) b(2,1)",
			want:  "+n(1, 2) +n(2, 1) +p(1)",
		},
		"a group in a recursion that it does not read": {
			rules: `p(X, count()) :- b(X, Y). p(Y, N) :- p(X, N), c(X, Y, _).`,
			facts: "b(1,1) b(1,2) c(1,7,0)",
			want:  "+p(1, 2) +p(7, 2)",
		},
		"a group of what a recursion gives": {
			rules: "p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), b(Y, Z). q(X, count()) :- p(X, Y).",
			facts: "b(1,2) b(2,3)",
			want:  "+p(1, 2) +p(1, 3) +p(2, 3) +q(1, 2) +q(2, 1)",
		},
		"twelve variables": {
			rules: "p(A, L) :- c(A,B,C), c(D,E,F), c(G,H,I), c(J,K,L).",
			facts: "c(1,2,3)",
			want:  "+p(1, 3)",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := compile(t, inputs, tt.rules, datalog.Options{})
			given := facts(t, split(tt.facts)...)
			require.NoError(t, e.Insert(given...))
			require.Equal(t, tt.want, step(t, e))
			// Everything leaves with the facts, but for what the rules say alone
			alone := compile(t, inputs, tt.rules, datalog.Options{})
			rest := step(t, alone)
			require.NoError(t, e.Delete(given...))
			left := map[string]bool{}
			for _, s := range strings.Fields(strings.ReplaceAll(tt.want+" "+step(t, e), ", ", ",")) {
				if s[0] == '+' {
					left[s[1:]] = true
				} else {
					delete(left, s[1:])
				}
			}
			rest = strings.ReplaceAll(strings.ReplaceAll(rest, "+", ""), ", ", ",")
			require.Equal(t, rest, strings.Join(slices.Sorted(maps.Keys(left)), " "), "what the rules give alone")
		})
	}
}

// split cuts "a(1) b(1, 2)" after each fact.
func split(s string) (all []string) {
	for part := range strings.SplitSeq(s, ")") {
		if part = strings.TrimSpace(part); part != "" {
			all = append(all, part+")")
		}
	}
	return
}

func Test_U_RefusedPrograms(t *testing.T) {
	const inputs = "a/1 b/2 next/2"
	var tests = map[string]struct{ rules, want string }{
		"unknown predicate": {
			rules: "p(X) :- a(X), !vexx(X).",
			want:  "vexx is neither an input nor concluded by a rule",
		},
		"arity in a body": {
			rules: "p(X) :- a(X, X).",
			want:  "a has 1 arguments elsewhere",
		},
		"arity in a head": {
			rules: "p(X) :- a(X). p(X, X) :- a(X).",
			want:  "p has 1 arguments elsewhere",
		},
		"free variable in the head": {
			rules: "p(X, Y) :- a(X).",
			want:  "Y gets no value",
		},
		"_ in the head": {
			rules: "p(_) :- a(X).",
			want:  "_ gets no value",
		},
		"free variable in a negation": {
			rules: "p(X) :- a(X), !b(X, Y).",
			want:  "Y gets no value",
		},
		"free variable in a condition": {
			rules: "p(X) :- a(X), Y < 3.",
			want:  "Y gets no value",
		},
		"_ in a condition": {
			rules: "p(X) :- a(X), _ < 3.",
			want:  "_ has no value",
		},
		"equal to nothing known": {
			rules: "p(X) :- a(X), Y = Z.",
		},
		"equalities that exclude each other": {
			rules: "p(X) :- a(X), X = 1, X = 2.",
			want:  "never holds",
		},
		"negates itself": {
			rules: "p(X) :- a(X), !p(X).",
			want:  "p depends on its own negation",
		},
		"negates itself through another": {
			rules: "p(X) :- a(X), !q(X). q(X) :- p(X).",
			want:  "own negation",
		},
		"round that does not grow": {
			rules: "p(K, X) :- a(X), next(J, K), !p(J, X).",
			want:  "own negation",
		},
		"round that may stay": {
			rules: "p(K, X) :- a(X), next(J, K), !p(J, X), J <= K.",
			want:  "own negation",
		},
		"round that goes down": {
			rules: "p(K, X) :- a(X), next(J, K), !p(J, X), J > K.",
			want:  "own negation",
		},
		"rounds that are constants, in a cycle": {
			rules: "p(1) :- !p(2). p(2) :- !p(1).",
			want:  "own negation",
		},
		"rounds that are constants, one after the other": {
			rules: "p(3) :- !p(2). p(2) :- !p(1).",
		},
		"round that grows by arithmetic": {
			rules: "p(K, X) :- next(K, X), next(J, _), K = J + 1, !p(J, X).",
		},
		"round that grows by arithmetic, backwards": {
			rules: "p(K, X) :- next(K, X), J = K - 1, !p(J, X).",
		},
		"round that stays by arithmetic": {
			rules: "p(K, X) :- next(K, X), J = K - 0, !p(J, X).",
			want:  "own negation",
		},
		"round that goes down by arithmetic": {
			rules: "p(K, X) :- next(K, X), J = K + 1, !p(J, X).",
			want:  "own negation",
		},
		"free variable in arithmetic": {
			rules: "p(Z) :- a(X), Z = X + Y.",
			want:  "Y gets no value",
		},
		"arithmetic that depends on itself": {
			rules: "p(Z) :- a(X), Z = Y + 1, Y = Z + 1.",
			want:  "gets no value",
		},
		"_ as a result": {
			rules: "p(X) :- a(X), _ = X + 1.",
			want:  "_ is not a name",
		},
		"aggregate through itself": {
			rules: "p(X, count()) :- b(X, Y), p(Y, Z).",
			want:  "p depends on itself through an aggregate",
		},
		"aggregate through a negation of itself": {
			rules: "q(X) :- p(X, _). p(X, count()) :- b(X, Y), !q(Y).",
			want:  "through an aggregate",
		},
		"_ in a group": {
			rules: "p(X, count()) :- b(X, _).",
			want:  "_ in a group",
		},
		"group without body": {
			rules: "p(count()) :- !a(1).",
			want:  "needs an atom",
		},
		"free variable in a group": {
			rules: "p(X, sum(Y)) :- a(X).",
			want:  "Y gets no value",
		},
		"group by a free variable": {
			rules: "p(Y, count()) :- a(X).",
			want:  "Y gets no value",
		},
		"policy that a step puts in force": {
			rules: `
			held(J, P) :- b(J, P).
			held(K, Q) :- fired(J, _, Q), next(J, K), J < K.
			fired(J, P, Q) :- held(J, P), b(P, Q), !blocked(J, Q).
			blocked(J, Q) :- denied(J, D), b(D, Q).
			denied(K, D) :- fired(J, _, D), next(J, K), J < K.
			denied(K, D) :- denied(J, D), next(J, K), J < K.`,
		},
		"next round without a condition": {
			rules: "p(K, X) :- b(K, X). p(K, X) :- next(J, K), a(X), !p(J, X).",
			want:  "own negation",
		},
		"cycle within a round": {
			rules: `
			p(K, X) :- next(_, K), a(X), !l(K, X).
			p(K, X) :- q(K, X).
			q(K, X) :- p(K, X).
			l(K, X) :- p(J, X), next(J, K), J < K.`,
			want: "unless Options.Rounds bounds them",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := datalog.Compile(parse(t, inputs, tt.rules), datalog.Options{})
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, datalog.ErrProgram)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

// Faults of all the rules are given at once.
func Test_U_AllFaults(t *testing.T) {
	_, err := datalog.Compile(parse(t, "a/1", "p(Y) :- a(X). q(X) :- b(X)."), datalog.Options{})
	require.ErrorContains(t, err, "Y gets")
	require.ErrorContains(t, err, "b is neither")
}

func Test_U_RefusedPrograms_MadeInGo(t *testing.T) {
	x := datalog.Var("X")
	a := datalog.Atom{Predicate: "a", Args: []datalog.Term{x}}
	one := []datalog.Relation{{Predicate: "a", Arity: 1}}
	wide := func(n int) datalog.Program {
		args := slices.Repeat([]datalog.Term{x}, n)
		return datalog.Program{Inputs: one, Rules: []datalog.Rule{{Head: datalog.Atom{Predicate: "p", Args: args}, Body: []datalog.Atom{a}}}}
	}
	many := datalog.Rule{Head: datalog.Atom{Predicate: "p"}}
	for i := range 25 {
		many.Body = append(many.Body, datalog.Atom{Predicate: "a", Args: []datalog.Term{datalog.Var(fmt.Sprint("X", i))}})
	}
	rule := func(r datalog.Rule) datalog.Program {
		r.Body = []datalog.Atom{a}
		if r.Head.Predicate == "" {
			r.Head = datalog.Atom{Predicate: "p", Args: []datalog.Term{x}}
		}
		return datalog.Program{Inputs: one, Rules: []datalog.Rule{r}}
	}
	head := func(t datalog.Term) datalog.Rule {
		return datalog.Rule{Head: datalog.Atom{Predicate: "p", Args: []datalog.Term{t}}}
	}
	var tests = map[string]struct {
		p    datalog.Program
		o    datalog.Options
		want error
	}{
		"twelve arguments": {
			p: wide(12),
		},
		"thirteen arguments": {
			p:    wide(13),
			want: datalog.ErrLimit,
		},
		"twenty-five variables": {
			p:    datalog.Program{Inputs: one, Rules: []datalog.Rule{many}},
			want: datalog.ErrLimit,
		},
		"input twice": {
			p:    datalog.Program{Inputs: slices.Concat(one, one)},
			want: datalog.ErrProgram,
		},
		"input without name": {
			p:    datalog.Program{Inputs: []datalog.Relation{{}}},
			want: datalog.ErrProgram,
		},
		"input that a rule concludes": {
			p:    rule(datalog.Rule{Head: a}),
			want: datalog.ErrProgram,
		},
		"comparison that does not exist": {
			p:    rule(datalog.Rule{Where: []datalog.Condition{{Left: x, Op: "~", Right: x}}}),
			want: datalog.ErrProgram,
		},
		"operation that does not exist": {
			p:    rule(datalog.Rule{Let: []datalog.Let{{Result: datalog.Var("Y"), Op: "^", Left: x, Right: x}}}),
			want: datalog.ErrProgram,
		},
		"aggregate that does not exist": {
			p:    rule(head(datalog.Aggregate("median", "X"))),
			want: datalog.ErrProgram,
		},
		"count of a variable": {
			p:    rule(head(datalog.Aggregate(datalog.Count, "X"))),
			want: datalog.ErrProgram,
		},
		"sum of nothing": {
			p:    rule(head(datalog.Aggregate(datalog.Total, ""))),
			want: datalog.ErrProgram,
		},
		"aggregate out of the head": {
			p:    rule(datalog.Rule{Where: []datalog.Condition{{Left: datalog.Aggregate(datalog.Total, "X"), Op: datalog.Less, Right: x}}}),
			want: datalog.ErrProgram,
		},
		"output that is an input": {
			p:    wide(1),
			o:    datalog.Options{Outputs: []string{"a"}},
			want: datalog.ErrProgram,
		},
		"output that does not exist": {
			p:    wide(1),
			o:    datalog.Options{Outputs: []string{"q"}},
			want: datalog.ErrProgram,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := datalog.Compile(tt.p, tt.o)
			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.want)
		})
	}
}

// The rules of the README, in the part on rounds.
func Test_U_Rounds(t *testing.T) {
	e := compile(t, "start/1 move/2 alarm/2 next/2", `
		acts(0, P) :- start(P).
		held(J, P) :- acts(J, P), !lost(J, P).
		acts(K, Q) :- held(J, P), move(P, Q), next(J, K), J < K.
		lost(K, P) :- acts(J, Q), alarm(Q, P), next(J, K), J < K.`, datalog.Options{Outputs: []string{"held"}})
	require.NoError(t, e.Insert(facts(t, "start(a)", "move(a, b)", "move(b, c)", "next(0, 1)", "next(1, 2)")...))
	require.Equal(t, "+held(0, a) +held(1, b) +held(2, c)", step(t, e))
	require.NoError(t, e.Insert(facts(t, "alarm(a, b)")...))
	require.Equal(t, "-held(1, b) -held(2, c)", step(t, e))
	require.NoError(t, e.Delete(facts(t, "next(1, 2)", "alarm(a, b)")...)) // a horizon of one round
	require.Equal(t, "+held(1, b)", step(t, e))
}

// With bounds, a round may contain a cycle: here, a token gives another at once.
func Test_U_BoundedRounds(t *testing.T) {
	const inputs = "start/1 move/2 reads/2 alarm/2 other/2"
	var tests = map[string]struct{ rules, output, facts, want, change, then string }{
		"cycle within a round": {
			rules: `
				acts(0, P) :- start(P).
				acts(K, Q) :- held(J, P), move(P, Q), K = J + 1.
				held(J, P) :- acts(J, P), !lost(J, P).
				held(J, Q) :- held(J, P), reads(P, Q), !lost(J, Q).
				lost(K, Q) :- held(J, P), alarm(P, Q), K = J + 1.`,
			output: "held",
			facts:  "start(a) move(a,b) reads(b,c) reads(c,b) alarm(a,b)",
			want:   "+held(0, a)",
			change: "alarm(a,b)",
			then:   "+held(1, b) +held(1, c)",
		},
		"any round before": {
			rules: `
				held(K, P) :- other(K, P), !held(J, P), other(J, _), J < K.
				held(K, P) :- held(K, Q), reads(Q, P).`,
			output: "held",
			facts:  "other(-1,x) other(1,a) other(2,a) reads(a,b) reads(b,a)",
			want:   "+held(1, a) +held(1, b) +held(2, a) +held(2, b)",
			change: "other(-1,x)",
			then:   "-held(1, a) -held(1, b)",
		},
		"rounds that are not from 0 to the last": {
			rules: `
				held(K, P) :- other(K, P), J = K - 1, !held(J, P).
				held(K, P) :- held(K, Q), reads(Q, P).`,
			output: "held",
			facts:  "other(-1,a) other(x,a) other(3,a) other(1,a)",
			want:   "+held(1, a)",
			change: "other(1,a)",
			then:   "-held(1, a)",
		},
		"nothing to conclude": {
			rules: `
				held(7, P) :- start(P), !held(6, P).
				lost(P) :- start(P), !held(7, P).`,
			output: "lost",
			facts:  "start(a)",
			want:   "+lost(a)",
			change: "start(a)",
			then:   "-lost(a)",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := compile(t, inputs, tt.rules, datalog.Options{Rounds: 2, Outputs: []string{tt.output}})
			require.NoError(t, e.Insert(facts(t, split(tt.facts)...)...))
			require.Equal(t, tt.want, step(t, e))
			require.NoError(t, e.Delete(facts(t, tt.change)...))
			require.Equal(t, tt.then, step(t, e))
		})
	}
}

func Test_U_Values(t *testing.T) {
	n, symbol, text := datalog.Number(-4), datalog.Symbol("a"), datalog.String("a")
	require.Equal(t, datalog.NumberKind, n.Kind())
	require.EqualValues(t, -4, n.Number())
	require.Equal(t, "a", symbol.Text())
	require.NotEqual(t, text, symbol)
}

func Test_U_RefusedFacts(t *testing.T) {
	e := compile(t, "a/1", "p(X) :- a(X).", datalog.Options{})
	for _, f := range facts(t, "p(1)", "q(1)", "a(1, 2)") {
		require.ErrorIs(t, e.Insert(f), datalog.ErrFact, "%v", f)
	}
	require.Empty(t, step(t, e))
}

// A conclusion with two justifications stays until both have left.
func Test_U_Firings(t *testing.T) {
	e := compile(t, "a/1 b/2", "p(X) :- a(X). p(X) :- b(X, _), a(1).", datalog.Options{Firings: true, Outputs: []string{"p"}})
	fired := func() string {
		var all []string
		for f, added := range e.Firings() {
			all = append(all, fmt.Sprint(added, " ", f.Rule, " ", f.Head, " ", f.Body))
		}
		slices.Sort(all)
		return strings.Join(all, "; ")
	}
	require.NoError(t, e.Insert(facts(t, "a(1)", "b(1, 2)", "b(1, 3)")...))
	require.Equal(t, "+p(1)", step(t, e))
	require.Equal(t, "true 0 p(1) [a(1)]; true 1 p(1) [b(1, _) a(1)]", fired())
	require.NoError(t, e.Delete(facts(t, "b(1, 2)", "b(1, 3)")...))
	require.Empty(t, step(t, e))
	require.Equal(t, "false 1 p(1) [b(1, _) a(1)]", fired())
	for range e.Firings() { // may stop early
		break
	}
}

// A rule that counts without end spends the budget of the step, which is undone.
func Test_U_CountWithoutEnd(t *testing.T) {
	e := compile(t, "a/1", "p(X) :- a(X). p(Y) :- p(X), Y = X + 1.", datalog.Options{})
	require.NoError(t, e.Insert(facts(t, "a(1)")...))
	require.ErrorIs(t, e.Step(t.Context(), 10_000, ""), dbsp.ErrBudget)
	require.NoError(t, e.Discard())
	require.NoError(t, e.Insert(facts(t, "a(9223372036854775806)")...))
	require.Equal(t, "+p(9223372036854775806) +p(9223372036854775807)", step(t, e))
}

// A group changes with what it holds, and leaves with it.
func Test_U_Groups(t *testing.T) {
	e := compile(t, "severity/2 affects/2", `
		risk(S, count(), max(X)) :- affects(V, S), severity(V, X).`,
		datalog.Options{Firings: true})
	require.NoError(t, e.Insert(facts(t, "severity(a, 5)", "severity(b, 9)", "affects(a, web)", "affects(b, web)", "affects(a, db)")...))
	require.Equal(t, "+risk(db, 1, 5) +risk(web, 2, 9)", step(t, e))

	require.NoError(t, e.Delete(facts(t, "affects(b, web)")...))
	require.Equal(t, "+risk(web, 1, 5) -risk(web, 2, 9)", step(t, e))
	var fired []string
	for f, added := range e.Firings() {
		fired = append(fired, fmt.Sprint(added, " ", f.Head, " ", f.Body))
	}
	slices.Sort(fired)
	require.Equal(t, []string{
		"false risk(web, 2, 9) [affects(a, web) severity(a, 5)]",
		"false risk(web, 2, 9) [affects(b, web) severity(b, 9)]",
		"true risk(web, 1, 5) [affects(a, web) severity(a, 5)]",
	}, fired)

	require.NoError(t, e.Delete(facts(t, "severity(a, 5)")...))
	require.Equal(t, "-risk(db, 1, 5) -risk(web, 1, 5)", step(t, e))
}

func Test_U_StepIsWholeOrNothing(t *testing.T) {
	e := compile(t, "b/2", "p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), b(Y, Z).", datalog.Options{})
	for i := range 50 {
		require.NoError(t, e.Insert(datalog.NewFact("b", datalog.Number(int64(i)), datalog.Number(int64(i+1)))))
	}
	require.ErrorIs(t, e.Step(t.Context(), 100, "a"), dbsp.ErrBudget)
	require.Empty(t, e.Mark())
	require.NoError(t, e.Discard())
	require.NoError(t, e.Insert(facts(t, "b(1, 2)")...))
	require.Equal(t, "+p(1, 2)", step(t, e))
	require.NotZero(t, e.Stats().Visited)
}

// New rules take over the facts of the old ones.
func Test_U_Save(t *testing.T) {
	const inputs = "a/1 b/2 c/1"
	e := compile(t, inputs, "p(X) :- a(X), X < 10. p(Y) :- p(X), b(X, Y). q(1) :- !a(1).", datalog.Options{})
	require.NoError(t, e.Insert(facts(t, "a(1)", "a(11)", "b(1, n)", "c(2)")...))
	require.NoError(t, e.Step(t.Context(), 1000, "offset 7"))
	require.NoError(t, e.Insert(facts(t, "a(5)")...)) // waits: it is not there yet
	require.Equal(t, "offset 7", e.Mark())

	o := compile(t, inputs, "r(X) :- a(X), !b(X, _). s(X) :- c(X).", datalog.Options{})
	require.NoError(t, e.Save(func(f datalog.Fact) error { return o.Insert(f) }))
	require.Equal(t, "+r(11) +s(2)", step(t, o))

	full := errors.New("disk full")
	require.ErrorIs(t, e.Save(func(datalog.Fact) error { return full }), full)
	require.Error(t, e.Save(func(f datalog.Fact) error { return e.Insert(f) }), "an engine changed while it was read")
}

// Enough facts for a step to use several goroutines, in rules that compare, compute and
// count: these share the numbers of the values. It is for the race detector too.
func Test_U_Workers(t *testing.T) {
	const rules = `
		far(X, Z) :- edge(X, Y), Z = Y + 100000, X < Y.
		near(X, D) :- edge(X, Y), D = Y - X, D < 50.
		many(X, count()) :- edge(X, Y).
		reach(Y) :- edge(0, Y).
		reach(Y) :- reach(X), edge(X, Y).
		out(X) :- edge(X, _), !reach(X).`
	var all []datalog.Fact
	for i := range int64(5_000) {
		all = append(all, datalog.Fact{Predicate: "edge", Args: []datalog.Value{datalog.Number(i / 3), datalog.Number(i * 7 % 5000)}})
	}
	alone := compile(t, "edge/2", rules, datalog.Options{})
	together := compile(t, "edge/2", rules, datalog.Options{Workers: 4})
	for _, e := range []*datalog.Engine{alone, together} {
		require.NoError(t, e.Insert(all...))
	}
	require.Equal(t, step(t, alone), step(t, together))
	for _, e := range []*datalog.Engine{alone, together} {
		require.NoError(t, e.Delete(all[:3_000]...))
	}
	require.Equal(t, step(t, alone), step(t, together))
	require.Equal(t, alone.Stats(), together.Stats())
}
