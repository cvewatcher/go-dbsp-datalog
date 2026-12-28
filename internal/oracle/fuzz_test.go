package oracle

import (
	"testing"
)

// FuzzEngine draws a program and its changes. After each step, the engine holds the
// perfect model, whatever happens on the way.
func FuzzEngine(f *testing.F) {
	for seed := range uint64(20) {
		f.Add(Seed(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := Engine(data); err != nil {
			t.Fatal(err)
		}
	})
}

// FuzzManyRules draws up to 100 rules, that share indexes and loops, and compares them
// with each rule alone in its engine.
func FuzzManyRules(f *testing.F) {
	for seed := range uint64(20) {
		f.Add(Seed(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := ManyRules(data); err != nil {
			t.Fatal(err)
		}
	})
}

// FuzzParse gives any text to the parser. What it accepts is written, then read, as the
// same program.
func FuzzParse(f *testing.F) {
	for _, s := range Texts {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if err := Parse(text); err != nil {
			t.Fatal(err)
		}
	})
}
