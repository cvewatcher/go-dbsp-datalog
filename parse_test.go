package datalog_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

func Test_U_Parse(t *testing.T) {
	x, y := datalog.Var("X"), datalog.Var("Y")
	atom := func(predicate string, args ...datalog.Term) datalog.Atom {
		return datalog.Atom{Predicate: predicate, Args: args}
	}
	number := func(n int64) datalog.Term {
		return datalog.Const(datalog.Number(n))
	}
	symbol := func(s string) datalog.Term {
		return datalog.Const(datalog.Symbol(s))
	}
	text := func(s string) datalog.Term {
		return datalog.Const(datalog.String(s))
	}
	var tests = map[string]struct {
		text string
		want []datalog.Rule
	}{
		"nothing": {},
		"blanks and comments": {
			text: " \t\r\n% a comment\r\n%% another, é, up to the end",
		},
		"facts": {
			text: `edge(a, b). p.q( 1,-2 ,"s" ) .r().`,
			want: []datalog.Rule{
				{Head: atom("edge", symbol("a"), symbol("b"))},
				{Head: atom("p")},
				{Head: atom("q", number(1), number(-2), text("s"))},
				{Head: atom("r")},
			},
		},
		"rule without blanks": {
			text: "p(X,Y):-q(X,_),!r(Y),s,X!=Y,X<Y.",
			want: []datalog.Rule{{
				Head:  atom("p", x, y),
				Body:  []datalog.Atom{atom("q", x, datalog.Var("_")), atom("s")},
				Not:   []datalog.Atom{atom("r", y)},
				Where: []datalog.Condition{{Left: x, Op: datalog.Different, Right: y}, {Left: x, Op: datalog.Less, Right: y}},
			}},
		},
		"blanks and comments everywhere": {
			text: "p % head\n ( X ) :- ! q % not\n ( X ) , X\n=\nY % )\n .",
			want: []datalog.Rule{{
				Head:  atom("p", x),
				Not:   []datalog.Atom{atom("q", x)},
				Where: []datalog.Condition{{Left: x, Op: datalog.Equal, Right: y}},
			}},
		},
		"comparisons": {
			text: "p :- 1 <= X, a >= X, a = X, 'A b' > \"c\", X < -1.",
			want: []datalog.Rule{{
				Head: atom("p"),
				Where: []datalog.Condition{
					{Left: number(1), Op: datalog.LessOrEqual, Right: x},
					{Left: symbol("a"), Op: datalog.GreaterOrEqual, Right: x},
					{Left: symbol("a"), Op: datalog.Equal, Right: x},
					{Left: symbol("A b"), Op: datalog.Greater, Right: text("c")},
					{Left: x, Op: datalog.Less, Right: number(-1)},
				},
			}},
		},
		"arithmetic": {
			text: "p :- X = Y+1, X = Y -1, X = Y--1, X = Y * 2, X=Y/2, X = Y mod 2, X = mod.",
			want: []datalog.Rule{{
				Head: atom("p"),
				Let: []datalog.Let{
					{Result: x, Op: datalog.Sum, Left: y, Right: number(1)},
					{Result: x, Op: datalog.Difference, Left: y, Right: number(1)},
					{Result: x, Op: datalog.Difference, Left: y, Right: number(-1)},
					{Result: x, Op: datalog.Product, Left: y, Right: number(2)},
					{Result: x, Op: datalog.Quotient, Left: y, Right: number(2)},
					{Result: x, Op: datalog.Remainder, Left: y, Right: number(2)},
				},
				Where: []datalog.Condition{{Left: x, Op: datalog.Equal, Right: symbol("mod")}},
			}},
		},
		"groups": {
			text: "p(X, count(), sum( Y ), min(Y), max (Y), sum) :- q(X, Y).",
			want: []datalog.Rule{{
				Head: atom("p", x, datalog.Aggregate(datalog.Count, ""), datalog.Aggregate(datalog.Total, "Y"),
					datalog.Aggregate(datalog.Least, "Y"), datalog.Aggregate(datalog.Greatest, "Y"), symbol("sum")),
				Body: []datalog.Atom{atom("q", x, y)},
			}},
		},
		"names": {
			text: "aB_1(_x, X_1y).",
			want: []datalog.Rule{{Head: atom("aB_1", datalog.Var("_x"), datalog.Var("X_1y"))}},
		},
		"escapes": {
			text: `p("a\"'\\\n\r\t\x7f\xFFé", 'a"\'', '').`,
			want: []datalog.Rule{{Head: atom("p", text("a\"'\\\n\r\t\x7f\xffé"), symbol(`a"'`), symbol(""))}},
		},
		"largest numbers": {
			text: "p(9223372036854775807, -9223372036854775808, 007, -0).",
			want: []datalog.Rule{{Head: atom("p", number(math.MaxInt64), number(math.MinInt64), number(7), number(0))}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := datalog.Parse(tt.text)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)

			var written string
			for _, r := range got {
				written += r.String()
			}
			again, err := datalog.Parse(written)
			require.NoError(t, err, written)
			require.Equal(t, got, again, written)
		})
	}
}

func Test_U_Parse_Refused(t *testing.T) {
	var tests = map[string]struct{ text, want string }{
		"end of a head": {
			text: "p(X",
			want: `line 1, column 4: ")" is expected, and the text ends`,
		},
		"place of a fault": {
			text: "p(X) :- q(X).\n% é\n\"é\" p(X).",
			want: "line 3, column 1: a name that starts with a lowercase letter is expected, and not '\"'",
		},
		"place after characters of several bytes": {
			text: `p("é" X).`,
			want: `line 1, column 7: ")" is expected, and not 'X'`,
		},
		"no full stop": {
			text: "p(X) :- q(X)",
			want: `"." is expected`,
		},
		"no literal": {
			text: "p(X) :- .",
			want: "a variable or a constant",
		},
		"comma at the end": {
			text: "p(X) :- q(X), .",
			want: "a variable or a constant",
		},
		"no argument": {
			text: "p(X, ) :- q(X).",
			want: "a variable or a constant",
		},
		"variable as a predicate": {
			text: "P(x).",
			want: "lowercase letter",
		},
		"negated condition": {
			text: "p(X) :- q(X), !X = 1.",
			want: "lowercase letter",
		},
		"negated head": {
			text: "!p(1).",
			want: "lowercase letter",
		},
		"term alone": {
			text: "p(X) :- X.",
			want: "a comparison is expected",
		},
		"function in a body": {
			text: "p(X) :- q(f(X)).",
			want: `")" is expected, and not '('`,
		},
		"function in a head": {
			text: "p(f(X)) :- q(X).",
			want: "f is not a function",
		},
		"sum of a constant": {
			text: "p(sum(1)) :- q(X).",
			want: "a variable is expected",
		},
		"count of a variable": {
			text: "p(count(X)) :- q(X).",
			want: `")" is expected, and not 'X'`,
		},
		"two operations": {
			text: "p(Y) :- q(X), Y = X + 1 + 1.",
			want: `"." is expected, and not '+'`,
		},
		"operation in another comparison": {
			text: "p(X) :- q(X), 3 < X + 1.",
			want: `"." is expected, and not '+'`,
		},
		"mod without a blank": {
			text: `p(Y) :- q(X), Y = X mod(2).`,
			want: `"." is expected, and not 'm'`,
		},
		"number beyond 64 bits": {
			text: "p(9223372036854775808).",
			want: "9223372036854775808 does not hold in 64 bits",
		},
		"float": {
			text: "p(1.5).",
			want: `")" is expected, and not '.'`,
		},
		"sign alone": {
			text: "p(-X).",
			want: "a digit is expected",
		},
		"string without an end": {
			text: `p("a).`,
			want: `"\"" is expected, and the text ends`,
		},
		"line in a string": {
			text: "p(\"a\n\").",
			want: `'\n' cannot be there`,
		},
		"tab in a string": {
			text: "p(\"a\t\").",
			want: `'\t' cannot be there`,
		},
		"unknown escape": {
			text: `p("\q").`,
			want: "an escape is",
		},
		"escape without its digits": {
			text: `p("\x4").`,
			want: "an escape is",
		},
		"bytes that are not UTF-8 in a string": {
			text: "p(\"\xff\").",
			want: "byte 0xff is not UTF-8",
		},
		"bytes that are not UTF-8 in a comment": {
			text: "% \xff",
			want: "byte 0xff is not UTF-8",
		},
		"control character in a comment": {
			text: "% \x00",
			want: `'\x00' cannot be there`,
		},
		"query": {
			text: "p(X)?",
			want: `"." is expected`,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := datalog.Parse(tt.text)
			require.ErrorIs(t, err, datalog.ErrSyntax)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func Test_U_ParseFact(t *testing.T) {
	var tests = map[string]struct {
		text    string
		want    datalog.Fact
		refused string
	}{
		"arguments": {
			text: ` a(1, n, "s") `,
			want: datalog.NewFact("a", datalog.Number(1), datalog.Symbol("n"), datalog.String("s")),
		},
		"no argument": {
			text: "a",
			want: datalog.NewFact("a"),
		},
		"variable": {
			text:    "a(X)",
			refused: "X is a variable",
		},
		"any": {
			text:    "a(_)",
			refused: "_ is a variable",
		},
		"no end": {
			text:    "a(",
			refused: "the text ends",
		},
		"no predicate": {
			text:    "1",
			refused: "lowercase letter",
		},
		"two facts": {
			text:    "a(1) b(2)",
			refused: "the end of the fact is expected",
		},
		"rule": {
			text:    "a(1) :- b(1).",
			refused: "the end of the fact is expected",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := datalog.ParseFact(tt.text)
			if tt.refused != "" {
				require.ErrorIs(t, err, datalog.ErrSyntax)
				require.ErrorContains(t, err, tt.refused)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			again, err := datalog.ParseFact(got.String())
			require.NoError(t, err)
			require.Equal(t, got, again)
		})
	}
}
