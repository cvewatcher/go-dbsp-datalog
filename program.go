package datalog

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Kind of a value.
type Kind uint8

// The kinds, in the order in which values are compared.
const (
	NumberKind Kind = iota
	NameKind
	StringKind
)

// Value is a constant. Two values are the same when Go holds them equal: the name
// /a and the string "/a" differ.
type Value struct {
	kind   Kind
	number int64
	text   string
}

// Number is an integer.
func Number(n int64) Value {
	return Value{kind: NumberKind, number: n}
}

// Name identifies something, e.g. /service/billing.
func Name(s string) Value {
	return Value{kind: NameKind, text: s}
}

// String is a text.
func String(s string) Value {
	return Value{kind: StringKind, text: s}
}

// Kind tells which of Number, Name and String made the value.
func (v Value) Kind() Kind {
	return v.kind
}

// Number returns the integer of a number, and 0 for the others.
func (v Value) Number() int64 {
	return v.number
}

// Text returns the text of a name or of a string, and nothing for a number.
func (v Value) Text() string {
	return v.text
}

// String writes the value as a rule does.
func (v Value) String() string {
	switch v.kind {
	case NumberKind:
		return strconv.FormatInt(v.number, 10)

	case NameKind:
		return v.text

	default:
		return `"` + escapes.Replace(v.text) + `"`
	}
}

var escapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`, "\r", `\x0d`)

// Compare orders the values: numbers, then names, then strings.
func (v Value) Compare(o Value) int {
	return cmp.Or(cmp.Compare(v.kind, o.kind), cmp.Compare(v.number, o.number), cmp.Compare(v.text, o.text))
}

// Term is an argument in a rule: a variable, or a constant.
type Term struct {
	Variable string // empty for a constant
	Constant Value
}

// Any is the variable that matches anything, and that nothing else reads.
const Any = "_"

// Var is a variable.
func Var(name string) Term {
	return Term{Variable: name}
}

// Const is a constant.
func Const(v Value) Term {
	return Term{Constant: v}
}

func (t Term) isAny() bool {
	return t.Variable == Any
}

// String writes the term as a rule does.
func (t Term) String() string {
	if t.Variable != "" {
		return t.Variable
	}
	return t.Constant.String()
}

// Atom is a predicate and its arguments.
type Atom struct {
	Predicate string
	Args      []Term
}

// String writes the atom as a rule does.
func (a Atom) String() string {
	return a.Predicate + "(" + join(a.Args) + ")"
}

func join[T fmt.Stringer](all []T) string {
	var b strings.Builder
	for i, x := range all {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(x.String())
	}
	return b.String()
}

// Op is what a Condition compares with.
type Op string

// The comparisons. The order is the one of Value.Compare.
const (
	Equal          Op = "="
	Different      Op = "!="
	Less           Op = "<"
	LessOrEqual    Op = "<="
	Greater        Op = ">"
	GreaterOrEqual Op = ">="
)

// holds reads an order, for the comparisons that need one.
func (o Op) holds(order int) bool {
	switch o {
	case Less:
		return order < 0
	case LessOrEqual:
		return order <= 0
	case Greater:
		return order > 0
	default:
		return order >= 0
	}
}

func (o Op) known() bool {
	switch o {
	case Equal, Different, Less, LessOrEqual, Greater, GreaterOrEqual:
		return true
	}
	return false
}

// Condition compares two terms.
type Condition struct {
	Left  Term
	Op    Op
	Right Term
}

// String writes the condition as a rule does.
func (c Condition) String() string { return fmt.Sprintf("%v %s %v", c.Left, c.Op, c.Right) }

// Arithmetic is what a Let computes, on integers.
type Arithmetic string

// The operations. Quotient and Remainder round towards 0, as Go does.
const (
	Sum        Arithmetic = "fn:plus"
	Difference Arithmetic = "fn:minus"
	Product    Arithmetic = "fn:mult"
	Quotient   Arithmetic = "fn:div"
	Remainder  Arithmetic = "fn:mod"
)

// Let says that a term is the result of an operation, e.g. K = J + 1. It does not hold
// when there is no result: a value is not a number, the result does not hold in 64 bits,
// or it is a division by 0.
type Let struct {
	Result      Term
	Op          Arithmetic
	Left, Right Term
}

// String writes the operation as a rule does.
func (l Let) String() string { return fmt.Sprintf("%v = %s(%v, %v)", l.Result, l.Op, l.Left, l.Right) }

// Aggregate groups the values for which the body of a rule holds, and gives results for
// each group. Any cannot be in this body, as it would not tell whether what it matches
// counts. There is no group without values, hence no count of 0.
type Aggregate struct {
	By      []Term // variables whose values make a group, or none for a single one
	Results []Result
}

// Result gives a variable what is computed over a group.
type Result struct {
	Variable string
	Op       Reducer
	Of       Term // what Total, Least and Greatest read
}

// Reducer computes a value over a group.
type Reducer string

// The reducers. Least and Greatest follow the order of Value.Compare. A group whose Total
// does not exist, as in Let, gives nothing.
const (
	Count    Reducer = "fn:count"
	Total    Reducer = "fn:sum"
	Least    Reducer = "fn:min"
	Greatest Reducer = "fn:max"
)

// String writes the result as a rule does.
func (r Result) String() string {
	if r.Op == Count {
		return fmt.Sprintf("let %s = %s()", r.Variable, r.Op)
	}
	return fmt.Sprintf("let %s = %s(%v)", r.Variable, r.Op, r.Of)
}

// Rule gives its head for all the values of its variables such that the atoms of
// Body hold, none of Not does, and Where and Let are met. With an Aggregate, it gives
// its head for each group instead.
//
// Each variable has to be in Body, to be equal to one that is, or to come from them by
// Let. In Not, Any reads as "for no value at all".
//
// The first atom of Body is where the evaluation starts. The others follow by how
// many of their arguments are known by then.
type Rule struct {
	Head      Atom
	Body      []Atom
	Not       []Atom
	Where     []Condition
	Let       []Let
	Aggregate *Aggregate
}

// String writes the rule in the syntax of Mangle.
func (r Rule) String() string {
	var parts []string
	for _, a := range r.Body {
		parts = append(parts, a.String())
	}
	for _, l := range r.Let {
		parts = append(parts, l.String())
	}
	for _, a := range r.Not {
		parts = append(parts, "!"+a.String())
	}
	for _, c := range r.Where {
		parts = append(parts, c.String())
	}
	var s strings.Builder
	s.WriteString(r.Head.String())
	if parts != nil {
		s.WriteString(" :- " + strings.Join(parts, ", "))
	}
	if r.Aggregate != nil {
		s.WriteString(" |> do fn:group_by(" + join(r.Aggregate.By) + ")")
		for _, x := range r.Aggregate.Results {
			s.WriteString(", " + x.String())
		}
	}
	return s.String() + "."
}

// Variables lists those that have a value, each once: in the order of Body, then of Let,
// then of Aggregate.
func (r Rule) Variables() []string {
	all := r.values()
	if r.Aggregate != nil {
		for _, x := range r.Aggregate.Results {
			all = append(all, x.Variable)
		}
	}
	return all
}

// values lists the variables that have a value before any aggregate.
func (r Rule) values() (all []string) {
	add := func(t Term) {
		if t.Variable != "" && !t.isAny() && !slices.Contains(all, t.Variable) {
			all = append(all, t.Variable)
		}
	}
	for _, a := range r.Body {
		for _, t := range a.Args {
			add(t)
		}
	}
	for _, l := range r.Let {
		add(l.Result)
	}
	return
}

// Relation is a predicate whose facts are given.
type Relation struct {
	Predicate string
	Arity     int
}

// Program is a set of rules. A predicate that no rule concludes has to be in
// Inputs: a misspelled one would otherwise be a relation that is always empty.
type Program struct {
	Inputs []Relation
	Rules  []Rule
}

// Fact is a predicate that holds for some values.
type Fact struct {
	Predicate string
	Args      []Value
}

// NewFact returns a fact.
func NewFact(predicate string, args ...Value) Fact {
	return Fact{predicate, args}
}

// String writes the fact as a rule does.
func (f Fact) String() string {
	return f.Predicate + "(" + join(f.Args) + ")"
}
