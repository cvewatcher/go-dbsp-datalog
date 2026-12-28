package oracle

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/cvewatcher/go-dbsp"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

// MaxSize is the number of bytes that a check reads: beyond, they are not worth their
// time.
const MaxSize = 600

const budget = 1 << 20

// Seen tells what a check has met.
type Seen struct {
	Refused, Firings bool
	Bounded          bool // accepted because its rounds are
	Shape, Steps     int
	Program          datalog.Program
	Facts            []datalog.Fact // at the end
	Conclusions      []string
	Rules, Held      int // rules, and those that held at a step, when firings are known
	Groups, Computed int // the same as Held, for the rules with an aggregate, and with an operation
}

func text(f datalog.Firing) string {
	return fmt.Sprint(f.Rule, f.Head, f.Body, f.Not)
}

// Engine draws a program and changes from bytes. After each step, the engine has to
// hold the perfect model. On the way, steps lack budget, and engines give way to
// others.
func Engine(data []byte) (seen Seen, err error) {
	s := &source{bytes: data[:min(len(data), MaxSize)]}
	p, shape, first := s.draw()
	seen.Shape, seen.Program = shape, p
	seen.Firings = s.next(2) == 0
	options := datalog.Options{Firings: seen.Firings}
	if shape == Cycles || (shape == Rounds || shape == Almost) && s.next(2) == 0 {
		options.Rounds = lastRound
	}
	// A round comes from the first argument of an input
	beyond := func(f datalog.Fact) bool {
		k := f.Args[0]
		return options.Rounds > 0 && (k.Kind() != datalog.NumberKind || k.Number() < 0 || k.Number() > lastRound)
	}

	e, err := datalog.Compile(p, options)
	if errors.Is(err, datalog.ErrProgram) {
		if shape != Almost && shape != Free && !strings.Contains(err.Error(), "never holds") {
			return seen, fmt.Errorf("refused: %w\n%s", err, Text(p))
		}
		seen.Refused = true
		return seen, nil
	}
	if err != nil {
		return seen, err
	}

	first = slices.DeleteFunc(first, beyond)
	if options.Rounds > 0 {
		_, err := datalog.Compile(p, datalog.Options{})
		seen.Bounded = err != nil
	}
	facts := map[string]datalog.Fact{}
	for _, f := range first {
		facts[f.String()] = f
	}
	if err := e.Insert(first...); err != nil {
		return seen, err
	}
	held, fired, ever := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for seen.Steps = 0; seen.Steps < 8 && (seen.Steps == 0 || len(s.bytes) > 0); seen.Steps++ {
		if s.next(2) == 0 {
			for _, f := range s.support(p, p.Rules[s.next(len(p.Rules))], binding{}, 3) {
				if beyond(f) {
					continue
				}
				facts[f.String()] = f
				if err := e.Insert(f); err != nil {
					return seen, err
				}
			}
		}
		for range 1 + s.next(8) {
			f := s.fact(p)
			if beyond(f) {
				continue
			}
			if s.next(3) == 0 {
				delete(facts, f.String())
				err = e.Delete(f)
			} else {
				facts[f.String()] = f
				err = e.Insert(f)
			}
			if err != nil {
				return seen, err
			}
		}
		if s.next(4) == 0 {
			if err := e.Step(context.Background(), 1+s.next(40), ""); err != nil && !errors.Is(err, dbsp.ErrBudget) {
				return seen, err
			} else if err == nil {
				apply(e, held, fired)
			}
		}
		if err := e.Step(context.Background(), budget, ""); err != nil {
			return seen, fmt.Errorf("%w\n%s", err, Text(p))
		}
		apply(e, held, fired)

		seen.Facts = slices.Collect(maps.Values(facts))
		m, total := Perfect(p, seen.Facts)
		if !total {
			return seen, fmt.Errorf("accepted without a perfect model\n%s", Text(p))
		}
		if err := same("conclusions", held, conclusions(p, m)); err != nil {
			return seen, fmt.Errorf("step %d: %w\n%s%v", seen.Steps, err, Text(p), seen.Facts)
		}
		if seen.Firings {
			if err := same("firings", fired, firings(p, m)); err != nil {
				return seen, fmt.Errorf("step %d: %w\n%s%v", seen.Steps, err, Text(p), seen.Facts)
			}
			for f := range fired {
				rule, _, _ := strings.Cut(f, " ")
				ever[rule] = true
			}
		}

		if s.next(4) == 0 { // another engine takes over, with the facts only
			next, err := datalog.Compile(p, options)
			if err != nil {
				return seen, err
			}
			if err := e.Save(func(f datalog.Fact) error { return next.Insert(f) }); err != nil {
				return seen, err
			}
			if err := next.Step(context.Background(), budget, ""); err != nil {
				return seen, err
			}
			e, held, fired = next, map[string]bool{}, map[string]bool{}
			apply(e, held, fired)
		}
	}
	if seen.Firings {
		seen.Rules, seen.Held = len(p.Rules), len(ever)
		for i, r := range p.Rules {
			if !ever[fmt.Sprint(i)] {
				continue
			}
			if r.Groups() {
				seen.Groups++
			}
			if r.Let != nil {
				seen.Computed++
			}
		}
	}
	seen.Conclusions = slices.Sorted(maps.Keys(held))
	return seen, nil
}

func apply(e *datalog.Engine, held, fired map[string]bool) {
	set := func(m map[string]bool, k string, added bool) {
		if added == m[k] { // twice the same change
			m["twice "+k] = true
		}
		if added {
			m[k] = true
		} else {
			delete(m, k)
		}
	}
	for f, added := range e.Changes() {
		set(held, f.String(), added)
	}
	for f, added := range e.Firings() {
		set(fired, text(f), added)
	}
}

func same(what string, got, want map[string]bool) error {
	for k := range got {
		if !want[k] {
			return fmt.Errorf("%s: %s should not be there", what, k)
		}
	}
	for k := range want {
		if !got[k] {
			return fmt.Errorf("%s: %s is missing", what, k)
		}
	}
	return nil
}

// Text writes the rules of a program.
func Text(p datalog.Program) (s string) {
	for _, r := range p.Rules {
		s += r.String() + "\n"
	}
	return
}
