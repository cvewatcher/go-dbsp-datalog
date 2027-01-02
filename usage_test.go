package datalog_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rhizophora/go-dbsp"
	datalog "github.com/rhizophora/go-dbsp-datalog"
)

// used sums the usage of the operators that are for the same thing.
func used(t *testing.T, e *datalog.Engine) (by map[datalog.Usage]dbsp.Work, entries map[datalog.Usage]int) {
	t.Helper()
	all, err := e.Usage()
	require.NoError(t, err)
	by, entries = map[datalog.Usage]dbsp.Work{}, map[datalog.Usage]int{}
	var total dbsp.Work
	for _, u := range all {
		of := datalog.Usage{Predicate: u.Predicate, Round: u.Round, Rule: u.Rule, Firings: u.Firings}
		if u.Work != (dbsp.Work{}) {
			w := by[of]
			by[of] = dbsp.Work{Lookups: w.Lookups + u.Lookups, Pairs: w.Pairs + u.Pairs}
			total.Lookups += u.Lookups
			total.Pairs += u.Pairs
		}
		if u.Entries > 0 {
			entries[of] += u.Entries
		}
	}
	require.Equal(t, e.Stats().Work, total)
	return
}

func Test_U_Usage(t *testing.T) {
	predicate := func(name string) datalog.Usage { return datalog.Usage{Predicate: name, Round: -1, Rule: -1} }
	rule := func(name string, i int) datalog.Usage { return datalog.Usage{Predicate: name, Round: -1, Rule: i} }
	e := compile(t, "runs/2 calls/2 answered/1", `
		uses(S, M) :- runs(S, L), calls(L, M).
		open(S)    :- uses(S, _), !answered(S).`, datalog.Options{})

	require.NoError(t, e.Insert(facts(t, "runs(a, x)", "runs(b, x)", "runs(c, y)")...))
	step(t, e)
	work, entries := used(t, e)
	require.Equal(t, map[datalog.Usage]dbsp.Work{rule("uses", 0): {Lookups: 3}}, work)
	require.Equal(t, map[datalog.Usage]int{
		predicate(""):     1,
		predicate("runs"): 6, // the facts, and an index
	}, entries)

	require.NoError(t, e.Insert(facts(t, "calls(x, z)")...))
	require.Equal(t, "+open(a) +open(b) +uses(a, z) +uses(b, z)", step(t, e))
	work, _ = used(t, e)
	require.Equal(t, map[datalog.Usage]dbsp.Work{
		rule("uses", 0): {Lookups: 1, Pairs: 2}, // x, that a and b run
		rule("open", 1): {Lookups: 2},           // are a and b answered?
	}, work)

	require.NoError(t, e.Insert(facts(t, "answered(a)")...))
	require.Equal(t, "-open(a)", step(t, e))
	work, _ = used(t, e)
	require.Equal(t, map[datalog.Usage]dbsp.Work{rule("open", 1): {Lookups: 1, Pairs: 1}}, work)

	require.Empty(t, step(t, e))
	work, _ = used(t, e)
	require.Empty(t, work)
}

// One more round only makes the rules of this round work.
func Test_U_Usage_Rounds(t *testing.T) {
	e := compile(t, attackerInputs, attacker, datalog.Options{Rounds: 5, Firings: true})
	require.NoError(t, e.Insert(facts(t, "init(a)", "move(m, a, b)", "move(n, b, c)", "time(1)", "time(2)", "loss(1, b)")...))
	step(t, e)
	_, before := used(t, e)
	require.NoError(t, e.Insert(facts(t, "time(3)")...))
	step(t, e)
	work, after := used(t, e)
	rounds, firings := 0, 0
	for u, w := range work {
		if u.Firings {
			firings += w.Pairs
			continue
		}
		if u.Round == 4 { // looks for time(4), which is not there
			require.Zero(t, w.Pairs, "%+v", u)
			continue
		}
		require.Equal(t, 3, u.Round, "%+v", u)
		rounds += w.Pairs
	}
	require.NotZero(t, rounds)
	require.NotZero(t, firings)
	for u, n := range after {
		if u.Round >= 0 && u.Round < 3 {
			require.Equal(t, before[u], n, "%+v", u)
		}
	}
}

// A move that needs two principals does not pair all those that are held.
func Test_U_Order(t *testing.T) {
	e := compile(t, "held/3 move/3", `
		fired(S, J, R) :- held(S, J, P), move(P, Q, R), held(S, J, Q).`, datalog.Options{})
	for i := range 100 {
		require.NoError(t, e.Insert(datalog.NewFact("held", datalog.Symbol("s"), datalog.Number(0), datalog.Number(int64(i)))))
	}
	require.NoError(t, e.Insert(facts(t, "move(1, 2, 3)")...))
	require.Equal(t, "+fired(s, 0, 3)", step(t, e))
	require.Equal(t, 2, e.Stats().Pairs)
}
