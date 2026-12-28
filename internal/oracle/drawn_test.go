package oracle

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Programs drawn at random, of each shape. What is drawn is counted: a test that only
// draws refused programs would say nothing.
func Test_U_DrawnPrograms(t *testing.T) {
	accepted, refused := [shapes]int{}, [shapes]int{}
	var all Seen
	bounded := 0
	for seed := range uint64(4000) {
		s, err := Engine(Seed(seed))
		require.NoError(t, err, "seed %d", seed)
		if s.Refused {
			refused[s.Shape]++
			continue
		}
		accepted[s.Shape]++
		if s.Bounded {
			bounded++
		}
		all.Steps += s.Steps
		all.Rules += s.Rules
		all.Held += s.Held
		all.Groups += s.Groups
		all.Computed += s.Computed
	}
	t.Logf("accepted %v, refused %v, by shape; %d steps; %d rules out of %d held, %d with groups, %d with operations; %d programs need bounded rounds",
		accepted, refused, all.Steps, all.Held, all.Rules, all.Groups, all.Computed, bounded)
	for shape, n := range accepted {
		require.GreaterOrEqual(t, n, 100, "programs of shape %d", shape)
	}
	require.GreaterOrEqual(t, refused[Free], 100, "free programs that are refused")
	require.GreaterOrEqual(t, bounded, 50)
	require.GreaterOrEqual(t, all.Groups, 100)
	require.GreaterOrEqual(t, all.Computed, 100)
}

// Programs of up to 100 rules, against each of their rules alone.
func Test_U_ManyRules(t *testing.T) {
	var all SeenLarge
	most := 0
	const n = 40
	for seed := range uint64(n) {
		s, err := ManyRules(Seed(seed))
		require.NoError(t, err, "seed %d", seed)
		all.Rules += s.Rules
		all.Held += s.Held
		all.Conclusions += s.Conclusions
		all.Loops += s.Loops
		all.Rounds += s.Rounds
		all.Groups += s.Groups
		all.Computed += s.Computed
		all.Steps += s.Steps
		most = max(most, s.Rules)
	}
	t.Logf("%d programs of %d rules at most: %+v", n, most, all)
	require.GreaterOrEqual(t, most, 80)
	require.GreaterOrEqual(t, all.Held, all.Rules*3/4, "rules that hold")
	require.NotZero(t, all.Rounds)
	require.NotZero(t, all.Groups)
	require.NotZero(t, all.Computed)
	require.GreaterOrEqual(t, all.Steps, 2*n)
}
