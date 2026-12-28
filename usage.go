package datalog

import (
	"fmt"

	"github.com/cvewatcher/go-dbsp"
)

// Usage is what an operator of the engine remembers, what it did in the last step, and what
// it is for. Sum over what you want to know, e.g. the entries of all, or the pairs of a rule.
type Usage struct {
	// Predicate is the one that the operator helps to conclude. What rules remember of a
	// predicate that they read is shared, and belongs to this predicate. It is empty for a
	// fact that the engine gives to rules without body.
	Predicate string

	// Round is the one of the copy, with Options.Rounds, or -1.
	Round int

	// Rule is the index in Program.Rules, or -1 for what concerns the whole predicate.
	Rule int

	// Firings tells that this is only there for Options.Firings.
	Firings bool

	// Kind is the one that go-dbsp gives to the operator, e.g. index, join or distinct.
	Kind string

	// Entries is the number of records that the operator remembers.
	Entries int

	dbsp.Work
}

// Usage gives the one of the operators that remember something, or that did in the last
// step. It goes through all of them, unlike Stats.
func (e *Engine) Usage() ([]Usage, error) {
	return e.circuit.usage()
}

// parts names the operators being built after what they are for.
type parts struct {
	circuit *dbsp.Circuit
	copy    map[string]copied
	known   map[string]Usage
	now     string
}

// set names what comes next. The function that it returns goes back to what it was before.
func (p *parts) set(name string, u Usage) (back func()) {
	if c, ok := p.copy[u.Predicate]; ok {
		u.Predicate, u.Round = c.predicate, c.round
	}
	before := p.now
	p.now, p.known[name] = name, u
	p.circuit.Part(name)
	return func() {
		p.now = before
		p.circuit.Part(before)
	}
}

func (p *parts) predicate(name string) (back func()) {
	return p.set(name, Usage{Predicate: name, Round: -1, Rule: -1})
}

func (p *parts) rule(r clean) {
	name := r.Head.Predicate
	p.set(fmt.Sprintf("%s, rule %d", name, r.from), Usage{Predicate: name, Round: -1, Rule: r.from})
}

func (p *parts) firings(r clean) {
	name := r.Head.Predicate
	p.set(fmt.Sprintf("%s, firings of rule %d", name, r.from), Usage{Predicate: name, Round: -1, Rule: r.from, Firings: true})
}

func (p *parts) usage(all []dbsp.Usage) (used []Usage) {
	for _, o := range all {
		if u, ok := p.known[o.Part]; ok && (o.Entries > 0 || o.Work != dbsp.Work{}) {
			u.Kind, u.Entries, u.Work = o.Kind, o.Entries, o.Work
			used = append(used, u)
		}
	}
	return
}
