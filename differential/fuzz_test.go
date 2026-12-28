package differential

import (
	"testing"

	"github.com/cvewatcher/go-dbsp-datalog/internal/oracle"
)

// FuzzSyntax makes sentences of the grammar, with a few faults or none. Parse has to read
// what go-abnf reads, and nothing else.
func FuzzSyntax(f *testing.F) {
	for seed := range uint64(20) {
		faults := oracle.Seed(seed + 20)[:3*(seed%3)]
		f.Add(oracle.Seed(seed), faults)
	}
	f.Fuzz(func(t *testing.T, tape, faults []byte) {
		if _, err := Syntax(Mutate(string(sentences.Generate(tape)), faults)); err != nil {
			t.Fatal(err)
		}
	})
}

// FuzzText gives any text to both.
func FuzzText(f *testing.F) {
	for _, text := range oracle.Texts {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if _, err := Syntax(text); err != nil {
			t.Fatal(err)
		}
	})
}

// FuzzShared makes texts that Mangle reads as well.
func FuzzShared(f *testing.F) {
	for seed := range uint64(20) {
		f.Add(oracle.Seed(seed))
	}
	f.Fuzz(func(t *testing.T, tape []byte) {
		if err := Shared(tape); err != nil {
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
