// Package platform is a model of a platform and of its attacker, whose facts are drawn.
package platform

import (
	_ "embed"
	"fmt"
	"math/rand/v2"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

//go:embed platform.dl
var rules string

// Program gives the rules, and the facts that they start from.
func Program() (datalog.Program, error) {
	all, err := datalog.Parse(rules)
	return datalog.Program{
		Rules: all,
		Inputs: []datalog.Relation{
			{Predicate: "runs", Arity: 2},       // service, library
			{Predicate: "calls", Arity: 2},      // library, library
			{Predicate: "vulnerable", Arity: 2}, // vulnerability, library
			{Predicate: "takeover", Arity: 1},   // vulnerability that gives its service away without other condition
			{Predicate: "answered", Arity: 2},   // service, vulnerability: the triage says that it is not exploitable
			{Predicate: "connects", Arity: 2},   // service, service
			{Predicate: "isolated", Arity: 1},   // service
			{Predicate: "allowed", Arity: 2},    // service, service: despite the isolation
			{Predicate: "mounts", Arity: 2},     // service, account
			{Predicate: "unmounted", Arity: 1},  // service
			{Predicate: "member", Arity: 2},     // principal, group
			{Predicate: "assigned", Arity: 2},   // principal, role
			{Predicate: "denied", Arity: 2},     // principal, role
			{Predicate: "manages", Arity: 2},    // role, service
			{Predicate: "deputy", Arity: 1},     // service that executes what it receives

			{Predicate: "foothold", Arity: 1}, // principal
			{Predicate: "next", Arity: 2},     // round, round
			{Predicate: "loss", Arity: 2},     // round, principal: e.g. a restart
			{Predicate: "abstain", Arity: 4},  // round, kind, from, to
			{Predicate: "trigger", Arity: 4},  // round, from, to, principal: what is lost when this move is made
		},
	}, err
}

// Rounds is how many times an attacker acts after its foothold.
const Rounds = 5

// Platform holds facts by predicate. Services live in zones of 50, which
// they seldom leave. The triage has answered nine findings out of ten.
type Platform struct {
	Rand  *rand.Rand
	Facts map[string][]datalog.Fact
	seen  map[string]bool
}

// Name gives the n-th thing of a kind.
func Name(kind string, n int) datalog.Value {
	return datalog.Symbol(fmt.Sprint(kind, "_", n))
}

func (p *Platform) add(predicate string, args ...datalog.Value) {
	f := datalog.NewFact(predicate, args...)
	if !p.seen[f.String()] {
		p.seen[f.String()] = true
		p.Facts[predicate] = append(p.Facts[predicate], f)
	}
}

// New draws a platform of n services. It is the same at each call.
func New(n int) *Platform {
	p := &Platform{rand.New(rand.NewPCG(7, 9)), map[string][]datalog.Fact{}, map[string]bool{}} // #nosec G404 -- the same at each run
	draw := p.Rand.IntN
	libraries, vulnerabilities, groups := max(400, n/5), max(200, n/20), n/20+1
	layer := libraries / 4
	calls, holds := make([][]int, libraries), make([][]int, libraries)
	for l := range libraries {
		for range 2 {
			if l/layer < 3 {
				to := (l/layer+1)*layer + draw(layer)
				calls[l] = append(calls[l], to)
				p.add("calls", Name("library", l), Name("library", to))
			}
		}
	}
	for v := range vulnerabilities {
		l := draw(libraries)
		holds[l] = append(holds[l], v)
		p.add("vulnerable", Name("cve", v), Name("library", l))
		p.add("takeover", Name("cve", v))
	}
	for g := range groups {
		if g > 0 {
			p.add("member", Name("group", g), Name("group", g/3))
		}
		if draw(3) == 0 {
			p.add("assigned", Name("group", g), Name("role", draw(groups)))
		}
		for range 3 {
			p.add("manages", Name("role", g), Name("service", draw(n)))
		}
	}
	for s := range n {
		self, account := Name("service", s), Name("account", s)
		var todo []int
		for range 3 {
			l := draw(layer)
			todo = append(todo, l)
			p.add("runs", self, Name("library", l))
		}
		done := map[int]bool{}
		for len(todo) > 0 {
			l := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if done[l] {
				continue
			}
			done[l] = true
			todo = append(todo, calls[l]...)
			for _, v := range holds[l] {
				if draw(10) > 0 {
					p.add("answered", self, Name("cve", v))
				}
			}
		}
		for range 3 {
			to := min(s/50*50+draw(50), n-1)
			if draw(20) == 0 {
				to = draw(n)
			}
			p.add("connects", self, Name("service", to))
			if draw(4) == 0 {
				p.add("allowed", self, Name("service", to))
			}
		}
		for predicate, one := range map[string]int{"isolated": 3, "deputy": 10, "unmounted": 2} {
			if (s*2654435761>>7)%(one*7) < 7 {
				p.add(predicate, self)
			}
		}
		p.add("mounts", self, account)
		p.add("member", account, Name("group", draw(groups)))
		if draw(20) == 0 {
			p.add("denied", account, Name("role", draw(groups)))
		}
	}
	for range 10 {
		p.add("foothold", Name("service", draw(n)))
	}
	for j := range Rounds {
		p.add("next", datalog.Number(int64(j)), datalog.Number(int64(j+1)))
	}
	return p
}
