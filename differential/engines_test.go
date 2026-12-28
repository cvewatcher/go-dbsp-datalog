package differential

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cvewatcher/go-dbsp-datalog/internal/oracle"
)

func Test_U_Mangle(t *testing.T) {
	n := 0
	for seed := range uint64(1500) {
		same, err := Compare(oracle.Seed(seed))
		require.NoError(t, err)
		if same {
			n++
		}
	}
	require.GreaterOrEqual(t, n, 300, "programs that are compared")
	t.Log(n, "programs give the same conclusions")
}
