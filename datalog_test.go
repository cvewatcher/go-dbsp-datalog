package datalog_test

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cvewatcher/go-dbsp"
	datalog "github.com/cvewatcher/go-dbsp-datalog"
	"github.com/cvewatcher/go-dbsp-datalog/mangle"
)

func compile(t *testing.T, text string, o datalog.Options) *datalog.Engine {
	t.Helper()
	p, err := mangle.Parse(strings.NewReader(text))
	require.NoError(t, err)
	e, err := datalog.Compile(p, o)
	require.NoError(t, err)
	return e
}

func facts(t *testing.T, texts ...string) (all []datalog.Fact) {
	t.Helper()
	for _, text := range texts {
		f, err := mangle.Fact(text)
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
	const inputs = "Decl a(X). Decl b(X, Y). Decl c(X, Y, Z).\n"
	for _, tt := range []struct{ name, rules, facts, want string }{
		{"copy", "p(X) :- a(X).", "a(1)", "+p(1)"},
		{"fact in the program", "p(1). q(X) :- p(X).", "", "+p(1) +q(1)"},
		{"constants", `p(X, "x") :- b(X, /n).`, `b(1, /n) b(2, "/n")`, `+p(1, "x")`},
		{"repeated variable", "p(X) :- b(X, X).", "b(1,1) b(1,2)", "+p(1)"},
		{"repeated variable in a join", "p(X) :- a(X), c(X, Y, Y).", "a(1) a(2) c(1,3,3) c(2,3,4)", "+p(1)"},
		{"any", "p(X) :- b(X, _), c(_, X, _).", "b(1,2) b(1,3) c(4,1,5) c(6,1,7)", "+p(1)"},
		{"negation of any", "p(X) :- a(X), !b(X, _).", "a(1) a(2) b(1,9)", "+p(2)"},
		{"negation of a repeated variable", "p(X) :- a(X), !b(X, X).", "a(1) a(2) b(1,2) b(2,2)", "+p(1)"},
		{"negation of a constant", "p(X) :- a(X), !b(X, 7).", "a(1) a(2) b(1,7) b(2,8)", "+p(2)"},
		{"no body", "p(1) :- !a(1). q(1) :- !a(2).", "a(1)", "+q(1)"},
		{"product", "p(X, Y) :- a(X), b(Y, _).", "a(1) a(2) b(3,0)", "+p(1, 3) +p(2, 3)"},
		{"different", "p(X, Y) :- a(X), a(Y), X != Y.", "a(1) a(2)", "+p(1, 2) +p(2, 1)"},
		{"order of numbers", "p(X) :- a(X), X < 10, X >= -2.", "a(9) a(10) a(-2) a(-3)", "+p(-2) +p(9)"},
		{"order of kinds", `p(X) :- a(X), 5 < X, X < "s".`, `a(5) a(6) a(/n) a("a") a("s")`, `+p("a") +p(/n) +p(6)`},
		{"equalities", "p(Y, Z) :- a(X), Y = X, Z = Y, X = W, W = 3.", "a(3) a(4)", "+p(3, 3)"},
		{"keys in another order", "p(X, Y) :- b(X, Y), b(Y, X).", "b(1,2) b(2,1) b(3,1)", "+p(1, 2) +p(2, 1)"},
		{"recursion", "p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), b(Y, Z).", "b(1,2) b(2,1)", "+p(1, 1) +p(1, 2) +p(2, 1) +p(2, 2)"},
		{"recursion on both sides", "p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), p(Y, Z).", "b(1,2) b(2,3) b(3,4)",
			"+p(1, 2) +p(1, 3) +p(1, 4) +p(2, 3) +p(2, 4) +p(3, 4)"},
		{"two predicates that need each other", "p(X) :- a(X). p(Y) :- q(X), b(X, Y). q(X) :- p(X), X != 9.", "a(1) b(1,9) b(9,2)", "+p(1) +p(9) +q(1)"},
		{"no support of its own", "p(X) :- q(X). q(X) :- p(X). r(X) :- a(X), !p(X).", "a(1)", "+r(1)"},
		{"five arguments", "p(X, Y, Z, X, Y) :- c(X, Y, Z). q(X) :- p(X, _, _, _, X).", "c(1,1,2) c(1,2,2)",
			"+p(1, 1, 2, 1, 1) +p(1, 2, 2, 1, 2) +q(1)"},
		{"arithmetic", "p(S, D, M, Q, R) :- b(X, Y), S = fn:plus(X, Y), D = fn:minus(X, Y), M = fn:mult(X, Y), Q = fn:div(X, Y), R = fn:mod(X, Y).",
			"b(-7,2)", "+p(-5, -9, -14, -3, -1)"},
		{"arithmetic without result", `p(Z) :- b(X, Y), Z = fn:div(X, Y).`, `b(1,0) b(/n,2) b(2,"2") b(-9223372036854775808,-1) b(8,2)`, "+p(4)"},
		{"arithmetic beyond 64 bits", `p(1) :- b(X, Y), Z = fn:plus(X, Y). p(2) :- b(X, Y), Z = fn:mult(X, Y). p(3) :- b(X, Y), Z = fn:minus(X, Y).`,
			`b(9223372036854775807,9223372036854775807)`, "+p(3)"},
		{"arithmetic that depends on another, in any order", "p(Z) :- a(X), Z = fn:mult(Y, 2), Y = fn:plus(X, 1).", "a(1)", "+p(4)"},
		{"arithmetic as a condition", "p(X, Y) :- b(X, Y), Y = fn:mult(X, X). q(X) :- b(X, _), 4 = fn:plus(X, 1).", "b(3,9) b(2,5)", "+p(3, 9) +q(3)"},
		{"arithmetic as a key", "p(X, Y) :- a(X), Z = fn:plus(X, 1), b(Z, Y).", "a(1) a(2) b(2,/n)", "+p(1, /n)"},
		{"arithmetic in a negation", "p(X) :- a(X), Z = fn:plus(X, 1), !a(Z).", "a(1) a(2)", "+p(2)"},
		{"arithmetic in a transform", "p(Z) :- a(X) |> let Y = fn:plus(X, 1), let Z = fn:plus(Y, 1).", "a(1)", "+p(3)"},
		{"arithmetic in a recursion", "p(X) :- a(X). p(Y) :- p(X), Y = fn:minus(X, 1), Y >= 0.", "a(2)", "+p(0) +p(1) +p(2)"},
		{"groups", "p(X, N, S, L, G) :- b(X, Y) |> do fn:group_by(X), let N = fn:count(), let S = fn:sum(Y), let L = fn:min(Y), let G = fn:max(Y).",
			"b(1,5) b(1,-2) b(1,5) b(2,3)", "+p(1, 2, 3, -2, 5) +p(2, 1, 3, 3, 3)"},
		{"a single group", "p(N) :- a(X) |> do fn:group_by(), let N = fn:count().", "a(1) a(2)", "+p(2)"},
		{"the same value several times in a group", "p(X, S) :- c(X, Y, Z) |> do fn:group_by(X), let S = fn:sum(Z).", "c(1,1,5) c(1,2,5)", "+p(1, 10)"},
		{"a total of what is not a number", "p(X, S) :- b(X, Y) |> do fn:group_by(X), let S = fn:sum(Y).", "b(1,2) b(1,/n) b(2,2)", "+p(2, 2)"},
		{"a total whose parts are beyond 64 bits", "p(S) :- a(X) |> do fn:group_by(), let S = fn:sum(X).",
			"a(9223372036854775807) a(1) a(-3)", "+p(9223372036854775805)"},
		{"the least and the greatest of any kind", "p(L, G) :- a(X) |> do fn:group_by(), let L = fn:min(X), let G = fn:max(X).", `a(3) a(/n) a("a")`, `+p(3, "a")`},
		{"a condition on a group", "n(X, N) :- b(X, Y) |> do fn:group_by(X), let N = fn:count(). p(X) :- n(X, N), N >= 2.", "b(1,1) b(1,2) b(2,1)", "+n(1, 2) +n(2, 1) +p(1)"},
		{"a group in a recursion that it does not read", `p(X, N) :- b(X, Y) |> do fn:group_by(X), let N = fn:count(). p(Y, N) :- p(X, N), c(X, Y, _).`,
			"b(1,1) b(1,2) c(1,7,0)", "+p(1, 2) +p(7, 2)"},
		{"a group of what a recursion gives", "p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), b(Y, Z). q(X, N) :- p(X, Y) |> do fn:group_by(X), let N = fn:count().",
			"b(1,2) b(2,3)", "+p(1, 2) +p(1, 3) +p(2, 3) +q(1, 2) +q(2, 1)"},
		{"twelve variables", "p(A, L) :- c(A,B,C), c(D,E,F), c(G,H,I), c(J,K,L).", "c(1,2,3)", "+p(1, 3)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := compile(t, inputs+tt.rules, datalog.Options{})
			given := facts(t, split(tt.facts)...)
			require.NoError(t, e.Insert(given...))
			require.Equal(t, tt.want, step(t, e))
			// Everything leaves with the facts, but for what the rules say alone
			alone := compile(t, inputs+tt.rules, datalog.Options{})
			rest := step(t, alone)
			require.NoError(t, e.Delete(given...))
			left := map[string]bool{}
			for s := range strings.FieldsSeq(strings.ReplaceAll(tt.want+" "+step(t, e), ", ", ",")) {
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
	const inputs = "Decl a(X). Decl b(X, Y). Decl next(J, K).\n"
	for _, tt := range []struct{ name, rules, want string }{
		{"unknown predicate", "p(X) :- a(X), !vexx(X).", "vexx is neither an input nor concluded by a rule"},
		{"arity in a body", "p(X) :- a(X, X).", "a has 1 arguments elsewhere"},
		{"arity in a head", "p(X) :- a(X). p(X, X) :- a(X).", "p has 1 arguments elsewhere"},
		{"free variable in the head", "p(X, Y) :- a(X).", "Y gets no value"},
		{"_ in the head", "p(_) :- a(X).", "_ gets no value"},
		{"free variable in a negation", "p(X) :- a(X), !b(X, Y).", "Y gets no value"},
		{"free variable in a condition", "p(X) :- a(X), Y < 3.", "Y gets no value"},
		{"_ in a condition", "p(X) :- a(X), _ < 3.", "_ has no value"},
		{"equal to nothing known", "p(X) :- a(X), Y = Z.", ""},
		{"equalities that exclude each other", "p(X) :- a(X), X = 1, X = 2.", "never holds"},
		{"negates itself", "p(X) :- a(X), !p(X).", "p depends on its own negation"},
		{"negates itself through another", "p(X) :- a(X), !q(X). q(X) :- p(X).", "own negation"},
		{"round that does not grow", "p(K, X) :- a(X), next(J, K), !p(J, X).", "own negation"},
		{"round that may stay", "p(K, X) :- a(X), next(J, K), !p(J, X), J <= K.", "own negation"},
		{"round that goes down", "p(K, X) :- a(X), next(J, K), !p(J, X), J > K.", "own negation"},
		{"rounds that are constants, in a cycle", "p(1) :- !p(2). p(2) :- !p(1).", "own negation"},
		{"rounds that are constants, one after the other", "p(3) :- !p(2). p(2) :- !p(1).", ""},
		{"round that grows by arithmetic", "p(K, X) :- next(K, X), next(J, _), K = fn:plus(J, 1), !p(J, X).", ""},
		{"round that grows by arithmetic, backwards", "p(K, X) :- next(K, X), J = fn:minus(K, 1), !p(J, X).", ""},
		{"round that stays by arithmetic", "p(K, X) :- next(K, X), J = fn:minus(K, 0), !p(J, X).", "own negation"},
		{"round that goes down by arithmetic", "p(K, X) :- next(K, X), J = fn:plus(K, 1), !p(J, X).", "own negation"},
		{"free variable in arithmetic", "p(Z) :- a(X), Z = fn:plus(X, Y).", "Y gets no value"},
		{"arithmetic that depends on itself", "p(Z) :- a(X), Z = fn:plus(Y, 1), Y = fn:plus(Z, 1).", "gets no value"},
		{"_ as a result", "p(X) :- a(X), _ = fn:plus(X, 1).", "_ is not a name"},
		{"aggregate through itself", "p(X, N) :- b(X, Y), p(Y, Z) |> do fn:group_by(X), let N = fn:count().", "p depends on itself through an aggregate"},
		{"aggregate through a negation of itself", "q(X) :- p(X, _). p(X, N) :- b(X, Y), !q(Y) |> do fn:group_by(X), let N = fn:count().", "through an aggregate"},
		{"_ in a group", "p(X, N) :- b(X, _) |> do fn:group_by(X), let N = fn:count().", "_ in a group"},
		{"group without body", "p(N) :- !a(1) |> do fn:group_by(), let N = fn:count().", "needs an atom"},
		{"variable out of its group", "p(Y, N) :- b(X, Y) |> do fn:group_by(X), let N = fn:count().", "Y has no single value in a group"},
		{"free variable in a group", "p(X, N) :- a(X) |> do fn:group_by(X), let N = fn:sum(Y).", "Y gets no value"},
		{"group by a free variable", "p(N) :- a(X) |> do fn:group_by(Y), let N = fn:count().", "Y gets no value"},
		{"result with a name that is taken", "p(X) :- a(X) |> do fn:group_by(), let X = fn:count().", "name of its own"},
		{"cycle within a round", `
			p(K, X) :- next(_, K), a(X), !l(K, X).
			p(K, X) :- q(K, X).
			q(K, X) :- p(K, X).
			l(K, X) :- p(J, X), next(J, K), J < K.`, "no cycle within a round"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p, err := mangle.Parse(strings.NewReader(inputs + tt.rules))
			require.NoError(t, err)
			_, err = datalog.Compile(p, datalog.Options{})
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
	p, err := mangle.Parse(strings.NewReader("Decl a(X). p(Y) :- a(X). q(X) :- b(X)."))
	require.NoError(t, err)
	_, err = datalog.Compile(p, datalog.Options{})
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
	for i := range 17 {
		many.Body = append(many.Body, datalog.Atom{Predicate: "a", Args: []datalog.Term{datalog.Var(fmt.Sprint("X", i))}})
	}
	for _, tt := range []struct {
		name string
		p    datalog.Program
		o    datalog.Options
		want error
	}{
		{"eight arguments", wide(8), datalog.Options{}, nil},
		{"nine arguments", wide(9), datalog.Options{}, datalog.ErrLimit},
		{"seventeen variables", datalog.Program{Inputs: one, Rules: []datalog.Rule{many}}, datalog.Options{}, datalog.ErrLimit},
		{"input twice", datalog.Program{Inputs: slices.Concat(one, one)}, datalog.Options{}, datalog.ErrProgram},
		{"input without name", datalog.Program{Inputs: []datalog.Relation{{}}}, datalog.Options{}, datalog.ErrProgram},
		{"input that a rule concludes", datalog.Program{Inputs: one, Rules: []datalog.Rule{{Head: a, Body: []datalog.Atom{a}}}},
			datalog.Options{}, datalog.ErrProgram},
		{"comparison that does not exist", datalog.Program{Inputs: one, Rules: []datalog.Rule{
			{Head: a, Body: []datalog.Atom{a}, Where: []datalog.Condition{{Left: x, Op: "~", Right: x}}},
		}}, datalog.Options{}, datalog.ErrProgram},
		{"operation that does not exist", datalog.Program{Inputs: one, Rules: []datalog.Rule{
			{Head: a, Body: []datalog.Atom{a}, Let: []datalog.Let{{Result: datalog.Var("Y"), Op: "fn:power", Left: x, Right: x}}},
		}}, datalog.Options{}, datalog.ErrProgram},
		{"reducer that does not exist", datalog.Program{Inputs: one, Rules: []datalog.Rule{
			{Head: datalog.Atom{Predicate: "p", Args: []datalog.Term{datalog.Var("N")}}, Body: []datalog.Atom{a},
				Aggregate: &datalog.Aggregate{Results: []datalog.Result{{Variable: "N", Op: "fn:median", Of: x}}}},
		}}, datalog.Options{}, datalog.ErrProgram},
		{"output that is an input", wide(1), datalog.Options{Outputs: []string{"a"}}, datalog.ErrProgram},
		{"output that does not exist", wide(1), datalog.Options{Outputs: []string{"q"}}, datalog.ErrProgram},
	} {
		_, err := datalog.Compile(tt.p, tt.o)
		if tt.want == nil {
			assert.NoError(t, err, tt.name)
		} else {
			assert.ErrorIs(t, err, tt.want, tt.name)
		}
	}
}

// The rules of the README, in the part on rounds.
func Test_U_Rounds(t *testing.T) {
	e := compile(t, `
		Decl start(P). Decl move(P, Q). Decl alarm(Q, P). Decl next(J, K).
		acts(0, P) :- start(P).
		held(J, P) :- acts(J, P), !lost(J, P).
		acts(K, Q) :- held(J, P), move(P, Q), next(J, K), J < K.
		lost(K, P) :- acts(J, Q), alarm(Q, P), next(J, K), J < K.`, datalog.Options{Outputs: []string{"held"}})
	require.NoError(t, e.Insert(facts(t, "start(/a)", "move(/a, /b)", "move(/b, /c)", "next(0, 1)", "next(1, 2)")...))
	require.Equal(t, "+held(0, /a) +held(1, /b) +held(2, /c)", step(t, e))
	require.NoError(t, e.Insert(facts(t, "alarm(/a, /b)")...))
	require.Equal(t, "-held(1, /b) -held(2, /c)", step(t, e))
	require.NoError(t, e.Delete(facts(t, "next(1, 2)", "alarm(/a, /b)")...)) // a horizon of one round
	require.Equal(t, "+held(1, /b)", step(t, e))
}

func Test_U_Values(t *testing.T) {
	n, name, text := datalog.Number(-4), datalog.Name("/a"), datalog.String("/a")
	require.Equal(t, datalog.NumberKind, n.Kind())
	require.EqualValues(t, -4, n.Number())
	require.Equal(t, "/a", name.Text())
	require.NotEqual(t, text, name)
}

func Test_U_RefusedFacts(t *testing.T) {
	e := compile(t, "Decl a(X). p(X) :- a(X).", datalog.Options{})
	for _, f := range facts(t, "p(1)", "q(1)", "a(1, 2)") {
		require.ErrorIs(t, e.Insert(f), datalog.ErrFact, "%v", f)
	}
	require.Empty(t, step(t, e))
}

// A conclusion with two justifications stays until both have left.
func Test_U_Firings(t *testing.T) {
	e := compile(t, "Decl a(X). Decl b(X, Y). p(X) :- a(X). p(X) :- b(X, _), a(1).", datalog.Options{Firings: true, Outputs: []string{"p"}})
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
	e := compile(t, "Decl a(X). p(X) :- a(X). p(Y) :- p(X), Y = fn:plus(X, 1).", datalog.Options{})
	require.NoError(t, e.Insert(facts(t, "a(1)")...))
	require.ErrorIs(t, e.Step(t.Context(), 10_000, ""), dbsp.ErrBudget)
	require.NoError(t, e.Discard())
	require.NoError(t, e.Insert(facts(t, "a(9223372036854775806)")...))
	require.Equal(t, "+p(9223372036854775806) +p(9223372036854775807)", step(t, e))
}

// A group changes with what it holds, and leaves with it.
func Test_U_Groups(t *testing.T) {
	e := compile(t, `Decl severity(V, N). Decl affects(V, S).
		risk(S, N, M) :- affects(V, S), severity(V, X) |> do fn:group_by(S), let N = fn:count(), let M = fn:max(X).`,
		datalog.Options{Firings: true})
	require.NoError(t, e.Insert(facts(t, "severity(/a, 5)", "severity(/b, 9)", "affects(/a, /web)", "affects(/b, /web)", "affects(/a, /db)")...))
	require.Equal(t, "+risk(/db, 1, 5) +risk(/web, 2, 9)", step(t, e))

	require.NoError(t, e.Delete(facts(t, "affects(/b, /web)")...))
	require.Equal(t, "+risk(/web, 1, 5) -risk(/web, 2, 9)", step(t, e))
	var fired []string
	for f, added := range e.Firings() {
		fired = append(fired, fmt.Sprint(added, " ", f.Head, " ", f.Body))
	}
	slices.Sort(fired)
	require.Equal(t, []string{
		"false risk(/web, 2, 9) [affects(/a, /web) severity(/a, 5)]",
		"false risk(/web, 2, 9) [affects(/b, /web) severity(/b, 9)]",
		"true risk(/web, 1, 5) [affects(/a, /web) severity(/a, 5)]",
	}, fired)

	require.NoError(t, e.Delete(facts(t, "severity(/a, 5)")...))
	require.Equal(t, "-risk(/db, 1, 5) -risk(/web, 1, 5)", step(t, e))
}

func Test_U_StepIsWholeOrNothing(t *testing.T) {
	e := compile(t, "Decl b(X, Y). p(X, Y) :- b(X, Y). p(X, Z) :- p(X, Y), b(Y, Z).", datalog.Options{})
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
	const inputs = "Decl a(X). Decl b(X, Y). Decl c(X)."
	e := compile(t, inputs+"p(X) :- a(X), X < 10. p(Y) :- p(X), b(X, Y). q(1) :- !a(1).", datalog.Options{})
	require.NoError(t, e.Insert(facts(t, "a(1)", "a(11)", "b(1, /n)", "c(2)")...))
	require.NoError(t, e.Step(t.Context(), 1000, "offset 7"))
	require.NoError(t, e.Insert(facts(t, "a(5)")...)) // waits: it is not there yet
	require.Equal(t, "offset 7", e.Mark())

	o := compile(t, inputs+"r(X) :- a(X), !b(X, _). s(X) :- c(X).", datalog.Options{})
	require.NoError(t, e.Save(func(f datalog.Fact) error { return o.Insert(f) }))
	require.Equal(t, "+r(11) +s(2)", step(t, o))

	full := errors.New("disk full")
	require.ErrorIs(t, e.Save(func(datalog.Fact) error { return full }), full)
	require.Error(t, e.Save(func(f datalog.Fact) error { return e.Insert(f) }), "an engine changed while it was read")
}
