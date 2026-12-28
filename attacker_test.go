package datalog_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

// An attacker that acts by rounds: what it does may trigger the loss of what it holds.
// Rounds are facts, and next bounds them.
const attacker = `
Decl init(Principal).
Decl next(Round, Round).
Decl move(Kind, From, To).
Decl loss(Round, Principal).
Decl abstain(Round, Kind).
Decl trig(Round, Kind, Principal).

acts(0, P)     :- init(P).
lost(J, P)     :- loss(J, P).
held(J, P)     :- acts(J, P), !lost(J, P).
fired(J, M, Q) :- held(J, P), move(M, P, Q), !abstain(J, M).
acts(K, P)     :- held(J, P), next(J, K), J < K.
acts(K, Q)     :- fired(J, _, Q), next(J, K), J < K.
lost(K, P)     :- fired(J, M, _), trig(J, M, P), next(J, K), J < K.
`

// The answers were worked out by hand: at which round each principal acts first. One
// engine goes from case to case by changes only, so that each follows retractions.
func Test_U_Attacker(t *testing.T) {
	const (
		common  = "move(/sat,/cm0,/sa) move(/adm,/cm0,/padm) move(/new,/sa,/pnew) "
		player  = common + "init(/host) move(/api,/host,/cm0) "
		insider = common + "init(/ops) move(/push,/ops,/cm0) "
		expose  = "move(/api,/ops,/cm0) "
		crash   = "trig(0,/push,/cm0) "
		revoked = "loss(1,/ops) "
	)
	cases := []struct{ facts, want string }{
		{player, "1 2 2 3"},
		{player + "loss(1,/cm0)", "1 3 3 4"},
		{player + "loss(2,/sa)", "1 2 2 4"},
		{insider, "1 2 2 3"},
		{insider + revoked, "1 2 2 3"},
		{insider + crash, "1 3 3 4"},
		{insider + crash + revoked, "1 never never never"},
		{insider + expose + crash + revoked, "1 never never never"},
		{insider + expose + crash + revoked + "abstain(0,/push)", "1 2 2 3"},
		{insider + "abstain(0,/sat) abstain(1,/sat) abstain(2,/sat) abstain(3,/sat) abstain(4,/sat) abstain(5,/sat)", "1 never 2 never"},
	}
	e := compile(t, attacker, datalog.Options{Outputs: []string{"acts"}})
	require.NoError(t, e.Insert(facts(t, "next(0,1)", "next(1,2)", "next(2,3)", "next(3,4)", "next(4,5)")...))

	held := map[string]bool{}
	var present []string
	r := rand.New(rand.NewPCG(1, 1))
	for range 20 {
		for _, i := range r.Perm(len(cases)) {
			require.NoError(t, e.Delete(facts(t, present...)...))
			present = split(cases[i].facts)
			require.NoError(t, e.Insert(facts(t, present...)...))
			for _, c := range strings.Fields(strings.ReplaceAll(step(t, e), ", ", ",")) {
				held[c[1:]] = c[0] == '+'
			}
			var got []string
			for _, p := range []string{"/cm0", "/sa", "/padm", "/pnew"} {
				at := slices.IndexFunc([]int{0, 1, 2, 3, 4, 5}, func(j int) bool { return held[fmt.Sprintf("acts(%d,%s)", j, p)] })
				if at < 0 {
					got = append(got, "never")
				} else {
					got = append(got, fmt.Sprint(at))
				}
			}
			require.Equal(t, cases[i].want, strings.Join(got, " "), cases[i].facts)
		}
	}
}
