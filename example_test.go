package datalog_test

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	datalog "github.com/rhizophora/go-dbsp-datalog"
)

const triage = `
uses(S, L) :- runs(S, L).
uses(S, M) :- uses(S, L), calls(L, M).
exploitable(S, V) :- uses(S, L), vulnerable(L, V), !answered(S, V).
`

func Example() {
	rules, err := datalog.Parse(triage)
	if err != nil {
		log.Fatal(err)
	}
	program := datalog.Program{
		Rules: rules,
		Inputs: []datalog.Relation{
			{Predicate: "runs", Arity: 2},       // service, library
			{Predicate: "calls", Arity: 2},      // library, library
			{Predicate: "vulnerable", Arity: 2}, // library, vulnerability
			{Predicate: "answered", Arity: 2},   // service, vulnerability
		},
	}
	engine, err := datalog.Compile(program, datalog.Options{Outputs: []string{"exploitable"}})
	if err != nil {
		log.Fatal(err)
	}

	step := func(change func(...datalog.Fact) error, facts ...string) {
		for _, text := range facts {
			f, err := datalog.ParseFact(text)
			if err != nil {
				log.Fatal(err)
			}
			if err := change(f); err != nil {
				log.Fatal(err)
			}
		}
		if err := engine.Step(context.Background(), 10_000, ""); err != nil {
			log.Fatal(err)
		}
		var lines []string
		for fact, added := range engine.Changes() {
			lines = append(lines, fmt.Sprintf("%-5v %v", added, fact))
		}
		slices.Sort(lines)
		fmt.Println(strings.Join(lines, "\n"))
	}

	step(engine.Insert, "runs(billing, web)", "runs(mail, log)", "calls(web, log)", "vulnerable(log, cve1)")
	fmt.Println("the triage answers for billing")
	step(engine.Insert, "answered(billing, cve1)")
	fmt.Println("the library is patched")
	step(engine.Delete, "vulnerable(log, cve1)")
	// Output:
	// true  exploitable(billing, cve1)
	// true  exploitable(mail, cve1)
	// the triage answers for billing
	// false exploitable(billing, cve1)
	// the library is patched
	// false exploitable(mail, cve1)
}
