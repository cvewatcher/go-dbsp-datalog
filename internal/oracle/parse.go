package oracle

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
	"github.com/cvewatcher/go-dbsp-datalog/mangle"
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
	"Decl a(X).\nDecl b(X, Y).\np(X) :- a(X), !b(X, _), X != 3, X < 4.",
	`p(/a/b, "c\n", -1). q(X) :- p(X, Y, Z), Y = X, :ge(Z, 2). # note`,
	"p(K, X) :- p(J, X), next(J, K), J < K.",
	"Decl a(X) descr [doc(\"x\")] bound [/name].",
	"p(X) :- q(X, Y) |> do fn:group_by(X), let N = fn:count().",
}

// Parse checks that a program that is read is the one that it writes.
func Parse(text string) error {
	if len(text) > MaxSize {
		return nil
	}
	p, err := mangle.Parse(strings.NewReader(text))
	if err != nil {
		return nil
	}
	written := Text(p)
	again, err := mangle.Parse(strings.NewReader(written))
	if err != nil {
		return fmt.Errorf("%w: %q", err, written)
	}
	if !reflect.DeepEqual(p.Rules, again.Rules) {
		return fmt.Errorf("%q is read as %v", written, again.Rules)
	}
	_, _ = datalog.Compile(p, datalog.Options{})
	return nil
}
