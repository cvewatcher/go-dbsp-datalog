package main

import (
	"embed"
	"fmt"
	"math/rand/v2"
	"slices"

	datalog "github.com/rhizophora/go-dbsp-datalog"
	"github.com/rhizophora/go-dbsp-datalog/internal/platform"
)

//go:embed programs
var programs embed.FS

// Case is a program, its facts, then changes. The first step gives all the facts. Values
// are integers, which all the engines have.
type Case struct {
	Name    string
	Program datalog.Program
	Outputs []string
	Steps   []Step
	ids     map[datalog.Value]int64
}

// Step is a change of the facts. A change is always followed by the one that undoes it.
type Step struct {
	Event          string
	Insert, Delete []datalog.Fact
}

func (s Step) undone() Step { return Step{s.Event, s.Delete, s.Insert} }

func read(name string, inputs ...datalog.Relation) datalog.Program {
	text, err := programs.ReadFile("programs/" + name + ".dl")
	must(err)
	rules, err := datalog.Parse(string(text))
	must(err)
	return datalog.Program{Inputs: inputs, Rules: rules}
}

func cases(changes int) (all []*Case) {
	for _, degree := range []float64{0.9, 1.5} {
		all = append(all, closure(300, degree, changes))
	}
	attacker, err := platform.Program()
	must(err)
	for _, n := range []int{1000, 10000} {
		p := platform.New(n)
		all = append(all, triage(p, n, changes))
		c := attack("attack", unroll(attacker, platform.Rounds), p, n, changes)
		c.Outputs = []string{"exploitable", "move"}
		for j := range platform.Rounds + 1 {
			c.Outputs = append(c.Outputs, fmt.Sprint("acts_", j), fmt.Sprint("fired_", j))
		}
		all = append(all, c)
		c = attack("rounds", attacker, p, n, changes)
		c.Outputs = []string{"exploitable", "move", "acts", "fired"}
		all = append(all, c)
	}
	for _, c := range all {
		c.integers()
	}
	return
}

// closure is a directed graph drawn at random, whose links are cut one at a time.
func closure(n int, degree float64, changes int) *Case {
	r := rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- the same at each run
	c := &Case{Name: fmt.Sprintf("closure/degree=%v", degree), Program: read("closure", datalog.Relation{Predicate: "edge", Arity: 2}), Outputs: []string{"path"}}
	var edges []datalog.Fact
	seen := map[string]bool{}
	for len(edges) < int(float64(n)*degree) {
		f := datalog.NewFact("edge", datalog.Number(int64(r.IntN(n))), datalog.Number(int64(r.IntN(n))))
		if !seen[f.String()] {
			seen[f.String()] = true
			edges = append(edges, f)
		}
	}
	c.Steps = []Step{{Event: "load", Insert: edges}}
	for range changes {
		s := Step{Event: "link", Delete: []datalog.Fact{edges[r.IntN(len(edges))]}}
		c.Steps = append(c.Steps, s, s.undone())
	}
	return c
}

func triage(p *platform.Platform, n, changes int) *Case {
	inputs := []datalog.Relation{
		{Predicate: "runs", Arity: 2},
		{Predicate: "calls", Arity: 2},
		{Predicate: "vulnerable", Arity: 2},
		{Predicate: "answered", Arity: 2},
	}
	c := &Case{Name: fmt.Sprintf("triage/services=%d", n), Program: read("triage", inputs...), Outputs: []string{"exploitable"}}
	c.platform(p, n, changes, "answer", "vulnerability")
	return c
}

func attack(name string, rules datalog.Program, p *platform.Platform, n, changes int) *Case {
	c := &Case{Name: fmt.Sprintf("%s/services=%d", name, n), Program: rules}
	c.platform(p, n, changes, "answer", "vulnerability", "network", "loss")
	c.batches(10, 100, 1000)
	return c
}

// batches replaces many facts at once, whatever they say, a few times.
func (c *Case) batches(sizes ...int) {
	r := rand.New(rand.NewPCG(5, 6)) // #nosec G404 -- the same at each run
	all := c.Steps[0].Insert
	for _, n := range sizes {
		for range 3 {
			s := Step{Event: fmt.Sprintf("%d-facts", n)}
			for _, i := range r.Perm(len(all))[:n] {
				s.Delete = append(s.Delete, all[i])
			}
			c.Steps = append(c.Steps, s, s.undone())
		}
	}
}

func (c *Case) platform(p *platform.Platform, n, changes int, events ...string) {
	load := Step{Event: "load"}
	for _, in := range c.Program.Inputs {
		load.Insert = append(load.Insert, p.Facts[in.Predicate]...)
	}
	c.Steps = []Step{load}
	r := rand.New(rand.NewPCG(3, 4)) // #nosec G404 -- the same at each run
	one := func(predicate string) []datalog.Fact {
		all := p.Facts[predicate]
		return []datalog.Fact{all[r.IntN(len(all))]}
	}
	for i := range changes {
		for _, event := range events {
			s := Step{Event: event}
			switch event {
			case "answer":
				s.Delete = one("answered")
			case "network":
				s.Delete = one("connects")
			case "loss":
				s.Insert = []datalog.Fact{datalog.NewFact("loss", datalog.Number(int64(r.IntN(platform.Rounds+1))), platform.Name("service", r.IntN(n)))}
			case "vulnerability":
				v := platform.Name("new", i)
				s.Insert = []datalog.Fact{datalog.NewFact("vulnerable", v, platform.Name("library", r.IntN(max(400, n/5))))}
				if len(events) > 2 {
					s.Insert = append(s.Insert, datalog.NewFact("takeover", v))
				}
			}
			c.Steps = append(c.Steps, s, s.undone())
		}
	}
}

// unroll gives a predicate by round to those that have rounds, for the engines that ask
// for stratified programs: acts(2, P) is acts_2(P).
func unroll(p datalog.Program, rounds int) datalog.Program {
	staged := []string{"acts", "lost", "held", "fired"}
	o := datalog.Program{}
	for _, in := range p.Inputs {
		if in.Predicate != "next" {
			o.Inputs = append(o.Inputs, in)
		}
	}
	for _, r := range p.Rules {
		if !slices.Contains(staged, r.Head.Predicate) {
			o.Rules = append(o.Rules, r)
			continue
		}
		grows := slices.ContainsFunc(r.Body, func(a datalog.Atom) bool { return a.Predicate == "next" })
		for j := range rounds + 1 {
			if grows && j == rounds || r.Head.Args[0].Variable == "" && j > 0 {
				continue
			}
			at := func(a datalog.Atom) datalog.Atom {
				n := datalog.Atom{Predicate: a.Predicate}
				for _, t := range a.Args {
					switch t.Variable {
					case "J":
						t = datalog.Const(datalog.Number(int64(j)))
					case "K":
						t = datalog.Const(datalog.Number(int64(j + 1)))
					}
					n.Args = append(n.Args, t)
				}
				if slices.Contains(staged, a.Predicate) {
					n.Predicate, n.Args = fmt.Sprintf("%s_%d", a.Predicate, n.Args[0].Constant.Number()), n.Args[1:]
				}
				return n
			}
			n := datalog.Rule{Head: at(r.Head)}
			for _, a := range r.Body {
				if a.Predicate != "next" {
					n.Body = append(n.Body, at(a))
				}
			}
			for _, a := range r.Not {
				n.Not = append(n.Not, at(a))
			}
			o.Rules = append(o.Rules, n)
		}
	}
	return o
}

// integers replaces names by numbers, beyond those of rounds.
func (c *Case) integers() {
	c.ids = map[datalog.Value]int64{}
	id := func(v datalog.Value) datalog.Value {
		if v.Kind() == datalog.NumberKind {
			return v
		}
		if _, ok := c.ids[v]; !ok {
			c.ids[v] = int64(100 + len(c.ids))
		}
		return datalog.Number(c.ids[v])
	}
	atom := func(a datalog.Atom) datalog.Atom {
		n := datalog.Atom{Predicate: a.Predicate}
		for _, t := range a.Args {
			if t.Variable == "" {
				t = datalog.Const(id(t.Constant))
			}
			n.Args = append(n.Args, t)
		}
		return n
	}
	rules := slices.Clone(c.Program.Rules)
	for i, r := range rules {
		n := datalog.Rule{Head: atom(r.Head), Where: r.Where}
		for _, a := range r.Body {
			n.Body = append(n.Body, atom(a))
		}
		for _, a := range r.Not {
			n.Not = append(n.Not, atom(a))
		}
		rules[i] = n
	}
	c.Program.Rules = rules
	facts := func(all []datalog.Fact) (n []datalog.Fact) {
		for _, f := range all {
			args := make([]datalog.Value, len(f.Args))
			for i, v := range f.Args {
				args[i] = id(v)
			}
			n = append(n, datalog.NewFact(f.Predicate, args...))
		}
		return
	}
	for i, s := range c.Steps {
		c.Steps[i].Insert, c.Steps[i].Delete = facts(s.Insert), facts(s.Delete)
	}
}

// arity gives the predicates of the program, in order.
func (c *Case) arity() (names []string, arity map[string]int) {
	arity = map[string]int{}
	for _, in := range c.Program.Inputs {
		arity[in.Predicate] = in.Arity
	}
	for _, r := range c.Program.Rules {
		arity[r.Head.Predicate] = len(r.Head.Args)
	}
	for name := range arity {
		names = append(names, name)
	}
	slices.Sort(names)
	return
}

// at gives the facts that are present after a step.
func (c *Case) at(step int) []datalog.Fact {
	present := map[string]datalog.Fact{}
	for _, f := range c.Steps[0].Insert {
		present[f.String()] = f
	}
	for _, s := range c.Steps[1 : step+1] {
		for _, f := range s.Insert {
			present[f.String()] = f
		}
		for _, f := range s.Delete {
			delete(present, f.String())
		}
	}
	all := make([]datalog.Fact, 0, len(present))
	for _, f := range present {
		all = append(all, f)
	}
	return all
}
