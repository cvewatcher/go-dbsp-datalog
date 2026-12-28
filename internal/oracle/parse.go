package oracle

import (
	"fmt"
	"math/rand/v2"
	"reflect"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

// Seed gives the bytes of a first program for FuzzEngine.
func Seed(seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, 11)) // #nosec G404 -- the same at each run
	b := make([]byte, MaxSize)
	for i := range b {
		b[i] = byte(r.IntN(256)) // #nosec G115 -- less than 256
	}
	return b
}

// Texts are the first ones of FuzzParse.
var Texts = []string{
	"p(X) :- a(X), !b(X, _), X != 3, X < 4.",
	`p(a, "c\n", -1, 'A "b"'). q(X) :- p(X, Y, Z), Y = X, Z >= 2. % note`,
	"p(K, X) :- p(J, X), next(_, K), K = J + 1, 0 = K mod 2.",
	"p(X, count(), sum(Y)) :- q(X, Y).",
	`p("\x00\xff\'").q:-p(_).`,
}

// Parse checks that a program that is read is the one that it writes.
func Parse(text string) error {
	if len(text) > MaxSize {
		return nil
	}
	rules, err := datalog.Parse(text)
	if err != nil {
		return nil
	}
	p := datalog.Program{Rules: rules}
	written := Text(p)
	again, err := datalog.Parse(written)
	if err != nil {
		return fmt.Errorf("%w: %q", err, written)
	}
	if !reflect.DeepEqual(rules, again) {
		return fmt.Errorf("%q is read as %v", written, again)
	}
	_, _ = datalog.Compile(p, datalog.Options{})
	return nil
}
