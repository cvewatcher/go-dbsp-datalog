package differential

import (
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	goabnf "github.com/pandatix/go-abnf"

	datalog "github.com/rhizophora/go-dbsp-datalog"
)

// longest is the size of the texts that are read: go-abnf explores every reading of a text,
// which takes a time that is cubic in its size.
const longest = 400

var (
	grammar   = load(datalog.Grammar)
	sentences = generator(grammar, "program")
)

func load(text string) *goabnf.Grammar {
	g, err := goabnf.ParseABNF([]byte(strings.ReplaceAll(text, "\n", "\r\n")))
	if err != nil {
		panic(err)
	}
	return g
}

func generator(g *goabnf.Grammar, rule string) *goabnf.ASTGenerator {
	s, err := goabnf.NewASTGenerator(g, rule, goabnf.WithMaxRepeat(3), goabnf.WithMaxDepth(16), goabnf.WithMaxLen(longest))
	if err != nil {
		panic(err)
	}
	return s
}

// Syntax gives a text to Parse, and to go-abnf with the grammar of Parse. Both have to read
// the same rules, or to refuse the text. It tells whether they read it.
func Syntax(text string) (bool, error) {
	if len(text) > longest {
		return false, nil
	}
	forest, err := goabnf.Parse([]byte(text), grammar, "program")
	if err != nil && !errors.Is(err, goabnf.ErrNoSolutionFound) {
		return false, err
	}
	rules, ours := datalog.Parse(text)
	if err != nil || !forest.Valid() {
		if ours == nil {
			return false, fmt.Errorf("%q is not in the grammar, and is read as %v", text, rules)
		}
		return false, nil
	}
	if forest.Ambiguous() {
		return false, fmt.Errorf("the grammar has %v readings of %q", forest.NumTrees(), text)
	}
	r := reader{text: text}
	want := r.program(forest.Tree())
	if r.large {
		if ours == nil {
			return false, fmt.Errorf("%q has a number beyond 64 bits, and is read as %v", text, rules)
		}
		return false, nil
	}
	if ours != nil {
		return false, fmt.Errorf("%q is in the grammar: %w", text, ours)
	}
	if !reflect.DeepEqual(rules, want) {
		return false, fmt.Errorf("%q is read as %v instead of %v", text, rules, want)
	}
	return true, nil
}

// reader makes rules from the tree of go-abnf.
type reader struct {
	text  string
	large bool // a number is beyond 64 bits
}

func (r *reader) of(t *goabnf.ParseTree) string {
	return r.text[t.Start:t.End]
}

// under lists the closest nodes that have one of these names.
func under(t *goabnf.ParseTree, names ...string) (all []*goabnf.ParseTree) {
	for _, c := range t.Children {
		found := false
		for _, name := range names {
			found = found || c.Rule == name
		}
		if found {
			all = append(all, c)
		} else {
			all = append(all, under(c, names...)...)
		}
	}
	return
}

func (r *reader) program(t *goabnf.ParseTree) (rules []datalog.Rule) {
	for _, clause := range under(t, "clause") {
		x := datalog.Rule{Head: r.atom(under(clause, "head")[0], "result")}
		for _, l := range under(clause, "literal") {
			r.literal(&x, l)
		}
		rules = append(rules, x)
	}
	return
}

func (r *reader) literal(x *datalog.Rule, t *goabnf.ParseTree) {
	if atoms := under(t, "atom"); atoms != nil {
		if a := r.atom(atoms[0], "term"); r.text[t.Start] == '!' {
			x.Not = append(x.Not, a)
		} else {
			x.Body = append(x.Body, a)
		}
		return
	}
	nodes := under(t, "term")
	var terms []datalog.Term
	for _, n := range nodes {
		terms = append(terms, r.term(n))
	}
	// Signs are what is between two terms, without gaps
	between := func(i int) string {
		s := ""
		at := nodes[i].End
		for _, g := range under(t, "gap", "space") {
			if g.Start >= nodes[i].End && g.End <= nodes[i+1].Start {
				s += r.text[at:g.Start]
				at = g.End
			}
		}
		return s + r.text[at:nodes[i+1].Start]
	}
	if len(terms) == 3 {
		x.Let = append(x.Let, datalog.Let{Result: terms[0], Op: datalog.Arithmetic(between(1)), Left: terms[1], Right: terms[2]})
		return
	}
	x.Where = append(x.Where, datalog.Condition{Left: terms[0], Op: datalog.Op(between(0)), Right: terms[1]})
}

func (r *reader) atom(t *goabnf.ParseTree, argument string) datalog.Atom {
	a := datalog.Atom{Predicate: r.of(under(t, "predicate")[0])}
	for _, n := range under(t, argument) {
		a.Args = append(a.Args, r.term(n))
	}
	return a
}

func (r *reader) term(t *goabnf.ParseTree) datalog.Term {
	n := under(t, "variable", "number", "symbol", "string")
	if len(n) == 0 {
		return datalog.Aggregate(datalog.Count, "")
	}
	text := r.of(n[0])
	switch n[0].Rule {
	case "variable":
		if t.Rule == "result" && len(under(t, "term")) == 0 {
			return datalog.Aggregate(datalog.Reducer(r.of(t)[:3]), text)
		}
		return datalog.Var(text)
	case "number":
		x, _ := new(big.Int).SetString(text, 10)
		r.large = r.large || !x.IsInt64()
		return datalog.Const(datalog.Number(x.Int64()))
	case "string":
		return datalog.Const(datalog.String(unquote(text)))
	}
	if text[0] == '\'' {
		text = unquote(text)
	}
	return datalog.Const(datalog.Symbol(text))
}

// unquote reads escapes as Go does, which has the same ones but for quotes.
func unquote(text string) string {
	inside := strings.NewReplacer(`\\`, `\\`, `\'`, `'`, `\"`, `\"`, `"`, `\"`).Replace(text[1 : len(text)-1])
	s, err := strconv.Unquote(`"` + inside + `"`)
	if err != nil {
		panic(fmt.Sprintf("%q: %v", text, err))
	}
	return s
}

// Mutate changes a text by the choices that the bytes give: it takes a byte off, repeats one,
// or puts one that has a meaning.
func Mutate(text string, tape []byte) string {
	const bytes = "pX_1-+*/%!=<>:,.()'\"\\ \nmod\xc3"
	b := []byte(text)
	for ; len(tape) >= 3 && len(b) > 0; tape = tape[3:] {
		at := (int(tape[0])<<8 | int(tape[1])) % len(b)
		switch c := int(tape[2]); c % 4 {
		case 0:
			b = append(b[:at], b[at+1:]...)
		case 1:
			b = append(b[:at+1], b[at:]...)
		default:
			b[at] = bytes[c/4%len(bytes)]
		}
	}
	return string(b)
}
