package differential

import (
	"math/rand"
	"testing"

	"github.com/stretchr/testify/require"
)

func drawn(t *testing.T, rule string, n int) (count [3]int) {
	g, err := sentences(rule)
	require.NoError(t, err)
	r := rand.New(rand.NewSource(1))
	for range n {
		text := string(g.GenerateRand(r))
		v, err := Read(text)
		require.NoError(t, err, "%q", text)
		count[v]++
	}
	return
}

func Test_U_Grammar(t *testing.T) {
	n := 5000
	got := drawn(t, "program", n)
	t.Log("the whole of Mangle: refused by both, by this module, read:", got)
	require.GreaterOrEqual(t, got[OnlyRefused], n/3)
	require.NotZero(t, got[BothRead])
	require.Equal(t, n, drawn(t, "datalog", n)[BothRead], "sentences of Datalog that are read")
	require.Equal(t, n, drawn(t, "almost", n)[OnlyRefused], "sentences beyond it that are refused")
}
