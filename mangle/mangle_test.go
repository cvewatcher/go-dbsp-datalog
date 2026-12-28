package mangle_test

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
	"github.com/cvewatcher/go-dbsp-datalog/mangle"
)

func Test_U_Parse(t *testing.T) {
	p, err := mangle.Parse(
		strings.NewReader(`Decl a(X, Y) descr [doc("what is given")]. Decl p(X). # both are fine`),
		strings.NewReader(`p(X) :- a(X, _), !q(/n/m, -3), X != "a\"b", X <= 4, Y = X, :lt(2, Y). q(/n/m, 1). r() :- p(1).
			s(X, N) :- a(X, Y), Z = fn:mult(Y, 2), fn:mod(Z, 3) = 1 |> do fn:group_by(X), let N = fn:max(Z). u(Z) :- p(X) |> let Z = fn:plus(X, 1).`))
	require.NoError(t, err)
	require.Equal(t, []datalog.Relation{{Predicate: "a", Arity: 2}}, p.Inputs)
	var got []string
	for _, r := range p.Rules {
		got = append(got, r.String())
	}
	want := []string{
		`p(X) :- a(X, _), !q(/n/m, -3), X != "a\"b", X <= 4, Y = X, 2 < Y.`,
		`q(/n/m, 1).`,
		`r() :- p(1).`,
		`s(X, N) :- a(X, Y), Z = fn:mult(Y, 2), 1 = fn:mod(Z, 3) |> do fn:group_by(X), let N = fn:max(Z).`,
		`u(Z) :- p(X), Z = fn:plus(X, 1).`,
	}
	require.Equal(t, want, got)
	again, err := mangle.Parse(strings.NewReader(strings.Join(got, "\n")))
	require.NoError(t, err)
	require.Equal(t, p.Rules, again.Rules)
}

func Test_U_Refused(t *testing.T) {
	for _, tt := range []struct{ text, want string }{
		{"p(X :- q(X).", "1:4"},
		{"p(X, N) :- q(X, Y) |> do fn:group_by(X), let N = fn:collect(Y).", "fn:collect"},
		{"p(X, N) :- q(X, Y) |> do fn:group_by(X), let N = fn:sum().", "arguments"},
		{"p(X, N) :- q(X, Y) |> do fn:group_by(X), let N = fn:count(Y).", "arguments"},
		{"p(M) :- q(X, Y) |> do fn:group_by(X), let N = fn:count() |> let M = fn:plus(N, 1).", "a single transform"},
		{"p(K) :- q(J), K = fn:plus(J, 1, 2).", "two arguments"},
		{"p(K) :- q(J), K = fn:plus(J, fn:plus(J, 1)).", "neither"},
		{"p(K) :- q(J), K = fn:sqrt(J).", "fn:sqrt"},
		{"p(fn:plus(X, 1)) :- q(X).", "neither"},
		{"p(1.5).", "1.5"},
		{"p([1]).", "neither"},
		{"p(X) :- q(X), !:lt(X, 3).", ":lt"},
		{"p(X) :- q(X), :string:contains(X, \"a\").", ":string:contains"},
		{"p(X)@[_, _] :- q(X).", "temporal"},
		{"p(X) :- <-[0s, 7s] q(X).", "not supported"},
		{"Package a!\np(1).", "packages"},
		{"Use a!\np(1).", "packages"},
		{"Decl p(X) bound [/name].", "bounds"},
		{"Decl p(X, Y) descr [merge([Y], \"m\")].", "merge"},
		{"Decl p(X). Decl p(X, Y).", "1 and 2 arguments"},
		{"p(1, 2). p(1). Decl p(X).", "declared with 1 arguments, and has 2"},
		{"Decl p(X). p(1, 2).", "declared with 1 arguments, and has 2"},
	} {
		_, err := mangle.Parse(strings.NewReader(tt.text))
		require.ErrorIs(t, err, mangle.ErrSyntax, tt.text)
		require.ErrorContains(t, err, tt.want, tt.text)
	}
	_, err := mangle.Parse(broken{})
	require.Error(t, err, "a text that cannot be read")
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func Test_U_Fact(t *testing.T) {
	f, err := mangle.Fact(`a(1, /n, "s")`)
	require.NoError(t, err)
	require.Equal(t, datalog.NewFact("a", datalog.Number(1), datalog.Name("/n"), datalog.String("s")), f)
	for _, text := range []string{"a(X)", "a(", "1", "a(fn:plus(1, 2))", "a(1) b(2)", "a(1). a(2).", "a(1) :- b(1)."} {
		_, err := mangle.Fact(text)
		require.ErrorIs(t, err, mangle.ErrSyntax, text)
	}
}
