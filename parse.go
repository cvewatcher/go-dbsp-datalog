package datalog

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Grammar is the one of the texts that Parse reads, in ABNF.
//
//go:embed datalog.abnf
var Grammar string

// Parse reads rules, e.g.
//
//	uses(S, L) :- runs(S, L).
//	uses(S, M) :- uses(S, L), calls(L, M).
//	exploitable(S, V) :- uses(S, L), vulnerable(L, V), !answered(S, V).
//
// It follows Grammar. Whether the rules have a meaning is for Compile to tell.
func Parse(text string) ([]Rule, error) {
	p := &parser{text: text}
	var rules []Rule
	for {
		p.gap()
		if p.at == len(text) {
			return rules, p.err
		}
		r := p.rule()
		if p.err != nil {
			return nil, p.err
		}
		rules = append(rules, r)
	}
}

// ParseFact reads a fact, as Fact.String writes it, e.g. runs(billing, web).
func ParseFact(text string) (Fact, error) {
	p := &parser{text: text}
	p.gap()
	a := p.atom()
	p.gap()
	if p.err == nil && p.at < len(text) {
		p.expected("the end of the fact")
	}
	f := Fact{Predicate: a.Predicate}
	for _, t := range a.Args {
		if t.Variable != "" && p.err == nil {
			p.err = fmt.Errorf("%w: %s is a variable, in the fact %s", ErrSyntax, t, text)
		}
		f.Args = append(f.Args, t.Constant)
	}
	if p.err != nil {
		return Fact{}, p.err
	}
	return f, nil
}

// parser goes through a text once, from left to right. After an error, it reads nothing
// more, so that only the first one is kept.
type parser struct {
	text string
	at   int
	err  error
}

func (p *parser) fail(format string, args ...any) {
	if p.err != nil {
		return
	}
	before := p.text[:p.at]
	line := 1 + strings.Count(before, "\n")
	column := 1 + utf8.RuneCountInString(before[1+strings.LastIndexByte(before, '\n'):])
	p.err = fmt.Errorf("%w: line %d, column %d: %s", ErrSyntax, line, column, fmt.Sprintf(format, args...))
}

func (p *parser) expected(what string) {
	if p.at == len(p.text) {
		p.fail("%s is expected, and the text ends", what)
		return
	}
	r, _ := utf8.DecodeRuneInString(p.text[p.at:])
	p.fail("%s is expected, and not %q", what, r)
}

// peek gives the next byte, or 0 when there is none.
func (p *parser) peek() byte {
	if p.err != nil || p.at == len(p.text) {
		return 0
	}
	return p.text[p.at]
}

// accept goes over this token if it comes next.
func (p *parser) accept(token string) bool {
	if p.err != nil || !strings.HasPrefix(p.text[p.at:], token) {
		return false
	}
	p.at += len(token)
	return true
}

func (p *parser) expect(token string) {
	if !p.accept(token) {
		p.expected(strconv.Quote(token))
	}
}

// gap goes over blanks and comments, and tells whether there was any.
func (p *parser) gap() bool {
	start := p.at
	for {
		switch p.peek() {
		case ' ', '\t', '\r', '\n':
			p.at++
		case '%':
			for p.err == nil && p.at < len(p.text) && p.text[p.at] != '\n' {
				p.character()
			}
		default:
			return p.at > start
		}
	}
}

// character goes over a character of a comment or of a quoted text.
func (p *parser) character() {
	r, size := utf8.DecodeRuneInString(p.text[p.at:])
	if r == utf8.RuneError && size == 1 {
		p.fail("byte %#x is not UTF-8", p.text[p.at])
		return
	}
	if r < ' ' && r != '\t' && r != '\r' || r == 0x7F {
		p.fail("%q cannot be there: escape it", r)
		return
	}
	p.at += size
}

func (p *parser) rule() Rule {
	r := Rule{Head: p.list(p.result)}
	p.gap()
	if p.accept(":-") {
		for more := true; more; more = p.accept(",") {
			p.gap()
			p.literal(&r)
			p.gap()
		}
	}
	p.expect(".")
	return r
}

func (p *parser) atom() Atom {
	return p.list(p.term)
}

// list reads a predicate and its arguments, if any.
func (p *parser) list(argument func() Term) Atom {
	a := Atom{Predicate: p.identifier()}
	start := p.at
	p.gap()
	if !p.accept("(") {
		p.at = start
		return a
	}
	p.gap()
	if p.accept(")") {
		return a
	}
	for more := true; more; more = p.accept(",") {
		p.gap()
		a.Args = append(a.Args, argument())
		p.gap()
	}
	p.expect(")")
	return a
}

// result reads an argument of a head.
func (p *parser) result() Term {
	start := p.at
	if !isLower(p.peek()) {
		return p.term()
	}
	op := Reducer(p.identifier())
	p.gap()
	if !p.accept("(") {
		p.at = start
		return p.term()
	}
	if !op.known() {
		p.at = start
		p.fail("%s is not a function: there are count, sum, min and max", op)
		return Term{}
	}
	p.gap()
	t := Term{Reducer: op}
	if op != Count {
		if c := p.peek(); !isUpper(c) && c != '_' {
			p.expected("a variable")
		}
		t.Variable = p.word()
		p.gap()
	}
	p.expect(")")
	return t
}

func (p *parser) literal(r *Rule) {
	if p.accept("!") {
		p.gap()
		r.Not = append(r.Not, p.atom())
		return
	}
	start := p.at
	if isLower(p.peek()) {
		a := p.atom()
		if end := p.at; a.Args != nil || p.text[end-1] == ')' || !p.compares() {
			p.at = end
			r.Body = append(r.Body, a)
			return
		}
		p.at = start // a symbol
	}

	left := p.term()
	p.gap()
	op := p.comparison()
	p.gap()
	right := p.term()
	if op == Equal {
		if arithmetic := p.arithmetic(); arithmetic != "" {
			p.gap()
			r.Let = append(r.Let, Let{Result: left, Op: arithmetic, Left: right, Right: p.term()})
			return
		}
	}
	r.Where = append(r.Where, Condition{Left: left, Op: op, Right: right})
}

// compares tells whether a comparison comes next.
func (p *parser) compares() bool {
	p.gap()
	return p.accept("!=") || p.accept("=") || p.accept("<") || p.accept(">")
}

func (p *parser) comparison() Op {
	for _, op := range []Op{Different, LessOrEqual, GreaterOrEqual, Equal, Less, Greater} { // long ones first
		if p.accept(string(op)) {
			return op
		}
	}
	p.expected("a comparison")
	return ""
}

// arithmetic goes over an operator if there is one, and otherwise stays where it is.
func (p *parser) arithmetic() Arithmetic {
	start := p.at
	apart := p.gap()
	for _, op := range []Arithmetic{Sum, Difference, Product, Quotient} {
		if p.accept(string(op)) {
			return op
		}
	}
	if apart && p.accept(string(Remainder)) && p.gap() {
		return Remainder
	}
	p.at = start
	return ""
}

func (p *parser) term() Term {
	switch c := p.peek(); {
	case isUpper(c) || c == '_':
		return Var(p.word())
	case isLower(c):
		return Const(Symbol(p.word()))
	case c == '\'':
		return Const(Symbol(p.quoted()))
	case c == '"':
		return Const(String(p.quoted()))
	case c == '-' || isDigit(c):
		return Const(Number(p.number()))
	}
	p.expected("a variable or a constant")
	return Term{}
}

func (p *parser) number() int64 {
	start := p.at
	p.accept("-")
	if !isDigit(p.peek()) {
		p.expected("a digit")
		return 0
	}
	for isDigit(p.peek()) {
		p.at++
	}
	n, err := strconv.ParseInt(p.text[start:p.at], 10, 64)
	if err != nil {
		text := p.text[start:p.at]
		p.at = start
		p.fail("%s does not hold in 64 bits", text)
	}
	return n
}

func (p *parser) identifier() string {
	if !isLower(p.peek()) {
		p.expected("a name that starts with a lowercase letter")
		return ""
	}
	return p.word()
}

func (p *parser) word() string {
	start := p.at
	for c := p.peek(); isUpper(c) || isLower(c) || isDigit(c) || c == '_'; c = p.peek() {
		p.at++
	}
	return p.text[start:p.at]
}

var escaped = map[byte]byte{'\\': '\\', '"': '"', '\'': '\'', 'n': '\n', 'r': '\r', 't': '\t'}

// quoted reads a text up to the quote that it starts with.
func (p *parser) quoted() string {
	quote := p.peek()
	p.at++
	var b strings.Builder
	for p.err == nil {
		start := p.at
		switch c := p.peek(); c {
		case quote:
			p.at++
			return b.String()
		case '\\':
			p.at++
			b.WriteByte(p.escape())
		case '\t', '\r':
			p.fail("%q cannot be there: escape it", c)
		default:
			if p.at == len(p.text) {
				p.expected(strconv.Quote(string(quote)))
				break
			}
			p.character()
			b.WriteString(p.text[start:p.at])
		}
	}
	return ""
}

func (p *parser) escape() byte {
	c := p.peek()
	if to, ok := escaped[c]; ok {
		p.at++
		return to
	}
	if p.accept("x") && len(p.text)-p.at >= 2 {
		if n, err := strconv.ParseUint(p.text[p.at:p.at+2], 16, 8); err == nil {
			p.at += 2
			return byte(n)
		}
	}
	p.fail(`an escape is \\, \", \', \n, \r, \t, or \x and two digits`)
	return 0
}

func isUpper(c byte) bool {
	return 'A' <= c && c <= 'Z'
}

func isLower(c byte) bool {
	return 'a' <= c && c <= 'z'
}

func isDigit(c byte) bool {
	return '0' <= c && c <= '9'
}
