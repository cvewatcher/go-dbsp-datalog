package datalog_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

// An attacker that acts by rounds: what it does may trigger the loss of what it holds.
// Rounds are numbers, that the facts of time bound.
const (
	attackerInputs = "init/1 time/1 move/3 loss/2 abstain/2 trig/3"

	attacker = `
acts(0, P)     :- init(P).
lost(J, P)     :- loss(J, P).
held(J, P)     :- acts(J, P), !lost(J, P).
fired(J, M, Q) :- held(J, P), move(M, P, Q), !abstain(J, M).
acts(K, P)     :- held(J, P), K = J + 1, time(K).
acts(K, Q)     :- fired(J, _, Q), K = J + 1, time(K).
lost(K, P)     :- fired(J, M, _), trig(J, M, P), K = J + 1, time(K).
`
)

// The answers were worked out by hand: at which round each principal acts first. One
// engine goes from case to case by changes only, so that each follows retractions. Rounds are
// iterations of a loop, or copies of the rules.
func Test_U_Attacker(t *testing.T) {
	const (
		common  = "move(sat,cm0,sa) move(adm,cm0,padm) move(new,sa,pnew) "
		player  = common + "init(host) move(api,host,cm0) "
		insider = common + "init(ops) move(push,ops,cm0) "
		expose  = "move(api,ops,cm0) "
		crash   = "trig(0,push,cm0) "
		revoked = "loss(1,ops) "
	)
	var tests = map[string]struct{ facts, want string }{
		"player": {
			facts: player,
			want:  "1 2 2 3",
		},
		"player, and a restart at round 1": {
			facts: player + "loss(1,cm0)",
			want:  "1 3 3 4",
		},
		"player, and a token that changes at round 2": {
			facts: player + "loss(2,sa)",
			want:  "1 2 2 4",
		},
		"insider": {
			facts: insider,
			want:  "1 2 2 3",
		},
		"insider whose access is revoked": {
			facts: insider + revoked,
			want:  "1 2 2 3",
		},
		"insider that triggers a crash": {
			facts: insider + crash,
			want:  "1 3 3 4",
		},
		"insider that triggers a crash, then is revoked": {
			facts: insider + crash + revoked,
			want:  "1 never never never",
		},
		"insider with two ways in, a crash, and revoked": {
			facts: insider + expose + crash + revoked,
			want:  "1 never never never",
		},
		"insider that avoids the crash": {
			facts: insider + expose + crash + revoked + "abstain(0,push)",
			want:  "1 2 2 3",
		},
		"insider that ignores the token": {
			facts: insider + "abstain(0,sat) abstain(1,sat) abstain(2,sat) abstain(3,sat) abstain(4,sat) abstain(5,sat)",
			want:  "1 never 2 never",
		},
	}
	for _, rounds := range []int{0, 5} {
		e := compile(t, attackerInputs, attacker, datalog.Options{Outputs: []string{"acts"}, Rounds: rounds})
		require.NoError(t, e.Insert(facts(t, "time(1)", "time(2)", "time(3)", "time(4)", "time(5)")...))

		held := map[string]bool{}
		var present []string
		names := slices.Sorted(maps.Keys(tests))
		r := rand.New(rand.NewPCG(1, 1))
		for range 20 {
			for _, i := range r.Perm(len(names)) {
				t.Run(fmt.Sprintf("%s/rounds=%d", names[i], rounds), func(t *testing.T) {
					tt := tests[names[i]]
					require.NoError(t, e.Delete(facts(t, present...)...))
					present = split(tt.facts)
					require.NoError(t, e.Insert(facts(t, present...)...))
					for _, c := range strings.Fields(strings.ReplaceAll(step(t, e), ", ", ",")) {
						held[c[1:]] = c[0] == '+'
					}
					var got []string
					for _, p := range []string{"cm0", "sa", "padm", "pnew"} {
						at := slices.IndexFunc([]int{0, 1, 2, 3, 4, 5}, func(j int) bool {
							return held[fmt.Sprintf("acts(%d,%s)", j, p)]
						})
						if at < 0 {
							got = append(got, "never")
						} else {
							got = append(got, fmt.Sprint(at))
						}
					}
					require.Equal(t, tt.want, strings.Join(got, " "))
				})
			}
		}
	}
}
