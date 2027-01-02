package differential

import (
	"math/rand"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rhizophora/go-dbsp-datalog/internal/oracle"
)

// Texts that Mangle reads as well.
func Test_U_Shared(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for range 5000 {
		tape := make([]byte, 400)
		for i := range tape {
			tape[i] = byte(r.Intn(256))
		}
		require.NoError(t, Shared(tape))
	}
}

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
