package datalog

import (
	"context"
	"fmt"
	"iter"
	"slices"

	"github.com/rhizophora/go-dbsp"
)

// Options of an engine. The zero value outputs all that the rules conclude.
type Options struct {
	// Outputs are the predicates whose changes are given.
	// None means all that rules conclude.
	Outputs []string

	// Firings is to also know which rules hold, and for which values.
	Firings bool

	// Rounds bounds those of the predicates that depend on their own negation, when it is
	// above 0: they then go from 0 to this one, and nothing is concluded at another. Each
	// has its own copy of the rules, in which a predicate may depend on itself, but not on
	// its negation.
	Rounds int

	// Workers is how many goroutines a step may use at once, 1 when it is not above. The
	// conclusions do not depend on it, and a step with few changes does not use them.
	Workers int
}

func (o Options) wants(predicate string) bool {
	return len(o.Outputs) == 0 || slices.Contains(o.Outputs, predicate)
}

// Engine maintains the conclusions of a program. As a map, it is not safe for
// concurrent use.
type Engine struct {
	program *checked
	places  []map[string]int // of the variables of each rule in a firing
	symbols *symbols
	circuit circuit
}

// Compile checks the program and returns an engine without facts. The error lists
// what is wrong in each rule.
func Compile(p Program, o Options) (*Engine, error) {
	c, err := check(p, o.Rounds)
	if err != nil {
		return nil, err
	}
	for _, name := range o.Outputs {
		if _, ok := c.arity[name]; !ok || c.input[name] {
			return nil, fmt.Errorf("%w: no rule concludes the output %s", ErrProgram, name)
		}
	}
	e := &Engine{program: c, symbols: newSymbols()}
	for _, r := range c.rules {
		e.places = append(e.places, positions(r))
	}
	e.circuit, err = build(c, e.symbols, o)
	return e, err
}

// Insert makes facts present, from the next step. Doing it again changes nothing.
// After an error, those before the wrong one are waiting.
func (e *Engine) Insert(facts ...Fact) error { return e.set(facts, true) }

// Delete makes facts absent, from the next step. After an error, those before the
// wrong one are waiting.
func (e *Engine) Delete(facts ...Fact) error { return e.set(facts, false) }

func (e *Engine) set(facts []Fact, present bool) error {
	for _, f := range facts {
		if !e.program.input[f.Predicate] {
			return fmt.Errorf("%w: %s is not an input: %v", ErrFact, f.Predicate, f)
		}
		if n := e.program.arity[f.Predicate]; n != len(f.Args) {
			return fmt.Errorf("%w: %s has %d arguments: %v", ErrFact, f.Predicate, n, f)
		}
		var args [len(wide{})]uint32
		for i, v := range f.Args {
			args[i] = e.symbols.of(v)
		}
		if err := e.circuit.set(f.Predicate, args[:len(f.Args)], present); err != nil {
			return err
		}
	}
	return nil
}

// Discard drops the changes that wait for the next step.
func (e *Engine) Discard() error {
	return e.circuit.discard()
}

// Step applies the changes that wait. It visits at most budget records, which bounds
// the time and the memory that it takes: beyond, it returns dbsp.ErrBudget.
//
// A step is whole or nothing. After an error, the engine is as before and the changes
// still wait: give a larger budget, or Discard them.
//
// The mark is free, e.g. a position in a journal. Mark returns it.
func (e *Engine) Step(ctx context.Context, budget int, mark string) error {
	return e.circuit.step(ctx, budget, mark)
}

// Mark returns the one of the last step that was done.
func (e *Engine) Mark() string {
	return e.circuit.mark()
}

// Stats describes the last step that was done: what it visited, and the work of its joins.
// Usage gives this work by rule.
func (e *Engine) Stats() dbsp.Stats {
	return e.circuit.stats()
}

// Changes gives the conclusions of the last step that appeared, with true, or that
// left, in no particular order.
func (e *Engine) Changes() iter.Seq2[Fact, bool] {
	return func(yield func(Fact, bool) bool) {
		e.circuit.changes(func(predicate string, args []uint32, added bool) bool {
			return yield(Fact{predicate, e.values(args)}, added)
		})
	}
}

// Firing is a rule that holds for some values.
type Firing struct {
	Rule int // index in Program.Rules
	Head Fact
	Body []Atom // in the order of the rule, with _ for an argument that it ignores
	Not  []Atom // the ones that it needs not to hold, in the same way
}

// Firings gives the ones of the last step that appeared, with true, or that left, in
// no particular order. It needs Options.Firings.
//
// A conclusion has a firing for each of its justifications. In a recursive predicate,
// some may rest on each other: an explanation starts from the inputs.
func (e *Engine) Firings() iter.Seq2[Firing, bool] {
	return func(yield func(Firing, bool) bool) {
		e.circuit.firings(func(rule int, values []uint32, added bool) bool {
			r := e.program.rules[rule]
			at, v := e.places[rule], e.values(values)
			f := Firing{
				Rule: rule,
				Head: Fact{Predicate: r.Head.Predicate},
			}
			for _, t := range fill(r.Head, at, v).Args {
				f.Head.Args = append(f.Head.Args, t.Constant)
			}
			for _, a := range r.Body {
				f.Body = append(f.Body, fill(a, at, v))
			}
			for _, a := range r.Not {
				f.Not = append(f.Not, fill(a, at, v))
			}
			return yield(f, added)
		})
	}
}

func fill(a Atom, at map[string]int, values []Value) Atom {
	args := slices.Clone(a.Args)
	for i, t := range args {
		if t.Variable != "" && !t.isAny() {
			args[i] = Const(values[at[t.Variable]])
		}
	}
	return Atom{a.Predicate, args}
}

func (e *Engine) values(symbols []uint32) []Value {
	all := make([]Value, len(symbols))
	for i, n := range symbols {
		all[i] = e.symbols.value(n)
	}
	return all
}

// Save gives each fact that is present in the inputs to write, in no particular order,
// and stops at the first error. It is what to insert in a new engine, for the same
// rules or for others. What rules conclude is not there, as its first step finds it
// again.
func (e *Engine) Save(write func(Fact) error) error {
	return e.circuit.save(func(predicate string, args []uint32) error {
		return write(Fact{predicate, e.values(args)})
	})
}
