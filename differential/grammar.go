// Package differential compares the compiler with other implementations: what it reads
// with the parser of Mangle, and what it concludes with other engines.
package differential

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"codeberg.org/TauCeti/mangle-go/ast"
	"codeberg.org/TauCeti/mangle-go/parse"
	goabnf "github.com/pandatix/go-abnf"

	"github.com/cvewatcher/go-dbsp-datalog/mangle"
)

//go:embed grammar.abnf
var grammar string

var generators = func() func(string) (*goabnf.ASTGenerator, error) {
	all := map[string]*goabnf.ASTGenerator{}
	return func(rule string) (g *goabnf.ASTGenerator, err error) {
		if all[rule] == nil {
			all[rule], err = sentences(rule)
		}
		return all[rule], err
	}
}()

// sentences generates texts from a rule of the grammar.
func sentences(rule string) (*goabnf.ASTGenerator, error) {
	g, err := goabnf.ParseABNF([]byte(strings.ReplaceAll(grammar, "\n", "\r\n")))
	if err != nil {
		return nil, err
	}
	return goabnf.NewASTGenerator(g, rule, goabnf.WithMaxRepeat(4), goabnf.WithMaxDepth(12), goabnf.WithMaxLen(600))
}

// Sentence makes a text from the choices that the bytes give, and reads it.
func Sentence(tape []byte, datalog bool) error {
	rule := "program"
	if datalog {
		rule = "datalog"
	}
	g, err := generators(rule)
	if err != nil {
		return err
	}
	text := string(g.Generate(tape))
	v, err := Read(text)
	if err == nil && datalog && v != BothRead {
		err = errors.New("not read")
	}
	if err != nil {
		return fmt.Errorf("%w\n%q", err, text)
	}
	return nil
}

// Verdict of Mangle and of this module on a text.
type Verdict int

// The verdicts that are right.
const (
	BothRefuse  Verdict = iota
	OnlyRefused         // Mangle reads something that is not Datalog
	BothRead
)

// Read gives a text to both parsers. This module has to read what Mangle reads, all of
// it, or to refuse it because it is not Datalog.
func Read(text string) (Verdict, error) {
	unit, err := parse.Unit(strings.NewReader(text))
	p, ours := mangle.Parse(strings.NewReader(text))
	if err != nil {
		if ours == nil {
			return 0, fmt.Errorf("Mangle refuses: %w", err)
		}
		return BothRefuse, nil
	}
	if ours != nil {
		if why := beyond(unit); why == "" {
			return 0, fmt.Errorf("refused, though it is Datalog: %w", ours)
		}
		return OnlyRefused, nil
	}
	if why := beyond(unit); why != "" {
		return 0, fmt.Errorf("read, though Mangle finds %s", why)
	}

	var written []io.Reader
	for _, r := range p.Rules {
		written = append(written, strings.NewReader(r.String()))
	}
	if len(written) != len(unit.Clauses) {
		return 0, fmt.Errorf("%d rules instead of %d", len(written), len(unit.Clauses))
	}
	for i, w := range written {
		again, err := parse.Unit(w)
		if err != nil || len(again.Clauses) != 1 {
			return 0, fmt.Errorf("%v is not a rule for Mangle: %w", p.Rules[i], errors.Join(err))
		}
		if got, want := parts(again.Clauses[0]), parts(unit.Clauses[i]); !slices.Equal(got, want) {
			return 0, fmt.Errorf("%q is read as %q", want, got)
		}
	}
	for _, d := range unit.Decls {
		a := d.DeclaredAtom.Predicate
		concluded := slices.ContainsFunc(unit.Clauses, func(c ast.Clause) bool { return c.Head.Predicate.Symbol == a.Symbol })
		given := false
		for _, in := range p.Inputs {
			given = given || in.Predicate == a.Symbol && in.Arity == a.Arity
		}
		if a.Symbol != "Package" && given == concluded {
			return 0, fmt.Errorf("%v: input is %v, concluded is %v", a, given, concluded)
		}
	}
	return BothRead, nil
}

// parts gives the head, then the premises in an order that does not depend on the text:
// it has no meaning, and this module groups them by kind.
func parts(c ast.Clause) []string {
	var all []string
	add := func(p ast.Term) { all = append(all, fmt.Sprintf("%T %v", p, p)) }
	for _, p := range c.Premises {
		if e, ok := p.(ast.Eq); ok {
			if _, ok := e.Left.(ast.ApplyFn); ok { // either side
				p = ast.Eq{Left: e.Right, Right: e.Left}
			}
		}
		add(p)
	}
	group := ""
	if t := c.Transform; t != nil && t.IsLetTransform() { // the same as a premise
		for _, s := range t.Statements {
			add(ast.Eq{Left: *s.Var, Right: s.Fn})
		}
	} else if t != nil {
		group = t.String()
	}
	slices.Sort(all)
	return append([]string{c.Head.String(), group}, all...)
}

// operation tells why a function is not one that this module has.
func operation(f ast.ApplyFn, term func(ast.BaseTerm) string) string {
	if !slices.Contains([]string{"fn:plus", "fn:minus", "fn:mult", "fn:div", "fn:mod"}, f.Function.Symbol) || len(f.Args) != 2 {
		return "a function " + f.String()
	}
	return term(f.Args[0]) + term(f.Args[1])
}

// computes tells why the transform of a rule is not one that this module has.
func computes(c ast.Clause, term func(ast.BaseTerm) string) string {
	t := c.Transform
	if t == nil {
		return ""
	}
	if t.Next != nil {
		return "a second transform"
	}
	for i, s := range t.Statements {
		name, args := s.Fn.Function.Symbol, s.Fn.Args
		why := ""
		for _, x := range args {
			why += term(x)
		}
		switch {
		case t.IsLetTransform():
			why += operation(s.Fn, term)
		case i == 0 && name == "fn:group_by":
			for _, x := range args {
				if _, ok := x.(ast.Variable); !ok {
					why += "a group by " + x.String()
				}
			}
		case i > 0 && name == "fn:count" && len(args) == 0:
		case i > 0 && (name == "fn:sum" || name == "fn:min" || name == "fn:max") && len(args) == 1:
		default:
			why += "a reducer " + s.Fn.String()
		}
		if why != "" {
			return why
		}
	}
	return ""
}

// beyond names something of the unit that is not Datalog. It looks at what Mangle read,
// and at nothing of this module.
func beyond(unit parse.SourceUnit) string {
	term := func(t ast.BaseTerm) string {
		switch t := t.(type) {
		case ast.Variable:
			return ""
		case ast.Constant:
			if t.Type == ast.NameType || t.Type == ast.StringType || t.Type == ast.NumberType {
				return ""
			}
		}
		return "a value " + t.String()
	}
	atom := func(a ast.Atom) string {
		for _, t := range a.Args {
			if why := term(t); why != "" {
				return why
			}
		}
		return ""
	}
	arity := map[string]int{}
	for _, d := range unit.Decls {
		a := d.DeclaredAtom
		if a.Predicate.Symbol == "Package" && len(d.Descr) == 1 && d.Descr[0].Args[0].Equals(ast.String("")) {
			continue
		}
		if n, ok := arity[a.Predicate.Symbol]; ok && n != a.Predicate.Arity {
			return "two arities of " + a.Predicate.Symbol
		}
		arity[a.Predicate.Symbol] = a.Predicate.Arity
		if a.Predicate.Symbol == "Package" || a.Predicate.Symbol == "Use" {
			return "a package"
		}
		if len(d.Bounds) > 0 || d.Constraints != nil {
			return "a constraint"
		}
		if why := atom(a); why != "" {
			return why
		}
		for _, x := range d.Descr {
			if s := x.Predicate.Symbol; s != "doc" && s != "arg" && s != "extensional" {
				return "a description " + s
			}
		}
	}
	for _, c := range unit.Clauses {
		if c.HeadTime != nil {
			return "a time"
		}
		if why := computes(c, term); why != "" {
			return why
		}
		if strings.HasPrefix(c.Head.Predicate.Symbol, ":") {
			return "a head " + c.Head.Predicate.Symbol
		}
		if n, ok := arity[c.Head.Predicate.Symbol]; ok && n != c.Head.Predicate.Arity {
			return "two arities of " + c.Head.Predicate.Symbol
		}
		if why := atom(c.Head); why != "" {
			return why
		}
		for _, p := range c.Premises {
			why := ""
			switch p := p.(type) {
			case ast.Atom:
				switch p.Predicate.Symbol {
				case ":lt", ":le", ":gt", ":ge":
					if len(p.Args) != 2 {
						return "a comparison of another arity"
					}
				default:
					if strings.HasPrefix(p.Predicate.Symbol, ":") {
						return "a predicate " + p.Predicate.Symbol
					}
				}
				why = atom(p)
			case ast.NegAtom:
				if strings.HasPrefix(p.Atom.Predicate.Symbol, ":") {
					return "a negated " + p.Atom.Predicate.Symbol
				}
				why = atom(p.Atom)
			case ast.Eq:
				left, function := p.Left.(ast.ApplyFn)
				right, both := p.Right.(ast.ApplyFn)
				switch {
				case function && both:
					why = "two functions"
				case function:
					why = operation(left, term) + term(p.Right)
				case both:
					why = operation(right, term) + term(p.Left)
				default:
					why = term(p.Left) + term(p.Right)
				}
			case ast.Ineq:
				why = term(p.Left) + term(p.Right)
			default:
				why = fmt.Sprintf("a premise %T", p)
			}
			if why != "" {
				return why
			}
		}
	}
	return ""
}
