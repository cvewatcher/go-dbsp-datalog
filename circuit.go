package datalog

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/cvewatcher/go-dbsp"
)

// A fact and the bindings of a rule are arrays, that Go compares and hashes quickly.
// They hold symbols, and 0 where nothing is needed. A program has the smallest
// arrays in which it holds.
type (
	small  = [4]uint32
	medium = [8]uint32
	wide   = [12]uint32
	large  = [16]uint32
	huge   = [24]uint32

	words interface {
		small | medium | wide | large | huge
	}
)

func first[W words](w W, n int) []uint32 {
	all := make([]uint32, n)
	for i := range all {
		all[i] = w[i]
	}
	return all
}

// circuit hides the size of the arrays.
type circuit interface {
	set(predicate string, args []uint32, present bool) error
	step(ctx context.Context, budget int, mark string) error
	discard() error
	mark() string
	stats() dbsp.Stats
	usage() ([]Usage, error)
	changes(yield func(predicate string, args []uint32, added bool) bool)
	firings(yield func(rule int, values []uint32, added bool) bool)
	save(write func(predicate string, args []uint32) error) error
}

// compiled has facts in arrays of type F and bindings in arrays of type B.
type compiled[F, B words] struct {
	*dbsp.Circuit
	arity   map[string]int
	inputs  map[string]*dbsp.SetInput[F]
	outputs []output[F]
	fired   []firing[B]
	always  *dbsp.SetInput[F] // has one fact, for the rules without body
	parts   *parts
}

type output[F words] struct {
	predicate string
	arity     int
	*dbsp.Output[F]
}

type firing[B words] struct {
	rule      int
	variables int
	*dbsp.Output[B]
}

func build(p *checked, s *symbols, o Options) (circuit, error) {
	arity, variables := 0, 0
	for _, n := range p.arity {
		arity = max(arity, n)
	}
	for _, r := range slices.Concat(p.rules, p.run) {
		variables = max(variables, len(r.all()))
	}
	switch {
	case arity <= len(small{}) && variables <= len(medium{}):
		return compile[small, medium](p, s, o)
	case arity <= len(medium{}) && variables <= len(large{}):
		return compile[medium, large](p, s, o)
	case arity <= len(wide{}) && variables <= len(huge{}):
		return compile[wide, huge](p, s, o)
	default:
		return nil, fmt.Errorf("%w: a predicate has %d arguments and a rule %d variables, for at most %d and %d",
			ErrLimit, arity, variables, len(wide{}), len(huge{}))
	}
}

func compile[F, B words](p *checked, s *symbols, o Options) (*compiled[F, B], error) {
	circuit := dbsp.NewCircuit()
	if err := circuit.Workers(o.Workers); err != nil {
		return nil, err
	}
	c := &compiled[F, B]{
		Circuit: circuit,
		arity:   p.arity,
		inputs:  map[string]*dbsp.SetInput[F]{},
		parts:   &parts{circuit: circuit, copy: p.copy, known: map[string]Usage{"": {Round: -1, Rule: -1}}},
	}
	c.always = dbsp.NewSetInput[F](c.Circuit, "always")
	outside := newPlace[F, B](s, c.parts, c.always.Stream, map[string]*dbsp.Stream[F]{})

	predicates := slices.Sorted(maps.Keys(p.arity))
	for _, name := range predicates {
		if p.input[name] {
			c.parts.predicate(name)
			c.inputs[name] = dbsp.NewSetInput[F](c.Circuit, name)
			outside.relations[name] = c.inputs[name].Stream
		}
	}

	for _, l := range p.level {
		outside.aggregate(p, l)
		if !l.recursive {
			name := l.predicates[0]
			all := outside.union(p, l, name)
			if !once(p, l) {
				all = dbsp.Distinct(all)
			}
			outside.relations[name] = all.Named(name)
			continue
		}
		results := dbsp.Loop(c.Circuit, func(b *dbsp.LoopBody) map[string]*dbsp.Stream[F] {
			inside := newPlace[F, B](s, c.parts, outside.always, maps.Clone(outside.relations))
			inside.groups = outside.groups
			variables := map[string]*dbsp.Variable[F]{}
			for _, name := range l.predicates {
				c.parts.predicate(name)
				variables[name] = dbsp.NewVariable[F](b, name)
				inside.relations[name] = variables[name].Stream
			}
			results := map[string]*dbsp.Stream[F]{}
			for _, name := range l.predicates {
				variables[name].Define(inside.union(p, l, name))
				results[name] = variables[name].Result()
			}
			return results
		})
		maps.Copy(outside.relations, results)
	}

	for _, name := range predicates {
		if o.wants(name) && !p.input[name] {
			c.parts.predicate(name)
			out := dbsp.NewOutput(outside.relations[name], name)
			c.outputs = append(c.outputs, output[F]{name, p.arity[name], out})
		}
	}
	if o.Firings {
		// Those of a loop are found again outside of it, where they have no iteration
		for i, r := range p.rules {
			c.parts.firings(r)
			out := dbsp.NewOutput(outside.firings(r), r.String())
			c.fired = append(c.fired, firing[B]{i, len(r.all()), out})
		}
	}
	return c, c.Build()
}

func (c *compiled[F, B]) set(predicate string, args []uint32, present bool) error {
	var f F
	for i, a := range args {
		f[i] = a
	}
	if present {
		return c.inputs[predicate].Insert(f)
	}
	return c.inputs[predicate].Delete(f)
}

func (c *compiled[F, B]) step(ctx context.Context, budget int, mark string) error {
	// At each step, as Discard drops it as well
	if err := c.always.Insert(*new(F)); err != nil {
		return err
	}
	return c.Step(ctx, budget, mark)
}

func (c *compiled[F, B]) discard() error    { return c.Discard() }
func (c *compiled[F, B]) mark() string      { return c.Mark() }
func (c *compiled[F, B]) stats() dbsp.Stats { return c.Stats() }

func (c *compiled[F, B]) usage() ([]Usage, error) {
	all, err := c.Usage()
	if err != nil {
		return nil, err
	}
	return c.parts.usage(all), nil
}

func (c *compiled[F, B]) changes(yield func(string, []uint32, bool) bool) {
	for _, o := range c.outputs {
		for f, w := range o.Change() {
			if !yield(o.predicate, first(f, o.arity), w > 0) {
				return
			}
		}
	}
}

func (c *compiled[F, B]) firings(yield func(int, []uint32, bool) bool) {
	for _, o := range c.fired {
		for b, w := range o.Change() {
			if !yield(o.rule, first(b, o.variables), w > 0) {
				return
			}
		}
	}
}

func (c *compiled[F, B]) save(write func(string, []uint32) error) error {
	s, err := c.State()
	if err != nil {
		return err
	}
	done := errors.New("inputs are done")
	err = c.Save(func(e dbsp.Entry) error {
		if e.Operator > len(c.inputs) { // they are the first operators, after always
			return done
		}
		f, ok := e.Record.(F)
		if name := s.Operators[e.Operator].Name; ok && c.inputs[name] != nil {
			return write(name, first(f, c.arity[name]))
		}
		return nil
	})
	if err == done { //nolint:errorlint // this very value
		return nil
	}
	return err
}
