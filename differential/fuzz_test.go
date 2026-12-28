package differential

import (
	"testing"

	"github.com/cvewatcher/go-dbsp-datalog/internal/oracle"
)

// FuzzGrammar makes sentences from the grammar of Mangle, or from its Datalog part. What
// Mangle reads is read here as well, all of it, or refused when it is not Datalog.
func FuzzGrammar(f *testing.F) {
	for seed := range uint64(20) {
		f.Add(oracle.Seed(seed), seed%2 == 0)
	}
	f.Fuzz(func(t *testing.T, tape []byte, datalog bool) {
		if err := Sentence(tape, datalog); err != nil {
			t.Fatal(err)
		}
	})
}

// FuzzMangle runs programs by changes, and compares with the engine of Mangle.
func FuzzMangle(f *testing.F) {
	for seed := range uint64(20) {
		f.Add(oracle.Seed(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := Compare(data); err != nil {
			t.Fatal(err)
		}
	})
}
