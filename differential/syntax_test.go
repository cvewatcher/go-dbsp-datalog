package differential

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/require"
)

// Sentences of the grammar, that have to be read, then the same with a few faults, that are
// often refused.
func Test_U_Syntax(t *testing.T) {
	var tests = map[string]struct {
		text       string // around an operation, or empty for a whole program
		faults     int
		read, most int // of 1000
	}{
		"sentences": {
			read: 900, // the others are too long, or have too large a number
			most: 1000,
		},
		"sentences with a fault": {
			faults: 1,
			read:   100,
			most:   900,
		},
		"sentences with three faults": {
			faults: 3,
			read:   50,
			most:   800,
		},
		"operations with a fault": {
			text:   "p:-%s.",
			faults: 1,
			read:   100,
			most:   900,
		},
	}
	operations := generator(grammar, "operation")
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := rand.New(rand.NewSource(1))
			read, n := 0, 1000
			for range n {
				tape := make([]byte, 3*tt.faults)
				for i := range tape {
					tape[i] = byte(r.Intn(256))
				}
				text := string(sentences.GenerateRand(r))
				if tt.text != "" {
					text = fmt.Sprintf(tt.text, operations.GenerateRand(r))
				}
				ok, err := Syntax(Mutate(text, tape))
				require.NoError(t, err)
				if ok {
					read++
				}
			}
			t.Log(read, "are read out of", n)
			require.GreaterOrEqual(t, read, tt.read*n/1000)
			require.LessOrEqual(t, read, tt.most*n/1000)
		})
	}
}
