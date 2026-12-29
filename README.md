<div align="center">
	<h1>go-dbsp-datalog</h1>
	<p>A Datalog to <a href="https://github.com/cvewatcher/go-dbsp">(Go-)DBSP</a> compiler, to maintain reasonings as facts evolve.</p>
	<a href="https://pkg.go.dev/github.com/cvewatcher/go-dbsp-datalog"><img src="https://shields.io/badge/-reference-blue?logo=go&style=for-the-badge" alt="reference"></a>
	<a href="https://coveralls.io/github/cvewatcher/go-dbsp-datalog?branch=main"><img src="https://img.shields.io/coverallsCoverage/github/cvewatcher/go-dbsp-datalog?style=for-the-badge" alt="Coverage Status"></a>
	<br>
	<a href="LICENSE"><img src="https://img.shields.io/github/license/cvewatcher/go-dbsp-datalog?style=for-the-badge" alt="License"></a>
	<a href="https://github.com/cvewatcher/go-dbsp-datalog/actions/workflows/ci.yaml"><img src="https://img.shields.io/github/actions/workflow/status/cvewatcher/go-dbsp-datalog/ci.yaml?style=for-the-badge&label=CI" alt="CI"></a>
	<a href="https://github.com/cvewatcher/go-dbsp-datalog/actions/workflows/codeql-analysis.yaml"><img src="https://img.shields.io/github/actions/workflow/status/cvewatcher/go-dbsp-datalog/codeql-analysis.yaml?style=for-the-badge&label=CodeQL" alt="CodeQL"></a>
	<a href="https://securityscorecards.dev/viewer/?uri=github.com/cvewatcher/go-dbsp-datalog"><img src="https://img.shields.io/ossf-scorecard/github.com/cvewatcher/go-dbsp-datalog?label=openssf%20scorecard&style=for-the-badge" alt="OpenSSF Scorecard"></a>
</div>

This module compiles Datalog rules into a DBSP circuit using [go-dbsp](https://github.com/cvewatcher/go-dbsp). You then give it facts, or take some back, and it tells which conclusions appeared and which ones left. A small change costs little, whatever the number of facts.

## An example

> Which service is exploitable? One that uses a library with a vulnerability, directly or not, unless the triage has answered.

It can be modeled in Datalog as the following reasoning rules.

```prolog
uses(S, L) :- runs(S, L).
uses(S, M) :- uses(S, L), calls(L, M).
exploitable(S, V) :- uses(S, L), vulnerable(L, V), !answered(S, V).
```

```go
rules, err := datalog.Parse(text)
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

if err := engine.Insert(
	datalog.NewFact("runs", datalog.Symbol("billing"), datalog.Symbol("web")),
	datalog.NewFact("calls", datalog.Symbol("web"), datalog.Symbol("log")),
	datalog.NewFact("vulnerable", datalog.Symbol("log"), datalog.Symbol("cve1")),
); err != nil {
	log.Fatal(err)
}
if err := engine.Step(ctx, 10_000, ""); err != nil {
	log.Fatal(err)
}
for fact, added := range engine.Changes() {
	fmt.Println(added, fact) // true exploitable(billing, cve1)
}
```

The next steps give:

| Change of the facts        | Change of the conclusions     |
|----------------------------|-------------------------------|
| `+answered(billing, cve1)` | `-exploitable(billing, cve1)` |
| `-answered(billing, cve1)` | `+exploitable(billing, cve1)` |
| `-calls(web, log)`         | `-exploitable(billing, cve1)` |

The rules became this circuit. A predicate that depends on itself is a loop, atoms are joins, and a negation is an antijoin:

<div align="center">
	<img src="res/rules.excalidraw.svg" alt="The rules of uses are in a loop, whose result is joined with vulnerable, then goes through an antijoin with answered">
</div>

## What rules can say

Datalog has no standard notation. This one is close to the [implementation of MITRE](https://datalog.sourceforge.net/datalog.html), and adds negation, comparisons, arithmetic and groups. [`datalog.abnf`](datalog.abnf) is its grammar, with these additions apart. Programs can also be built in Go, from `datalog.Rule`.

| | |
|---|---|
| Variables | start with an uppercase letter. `_` is any value |
| Values | symbols `billing` or `'any text'`, strings `"text"` and integers `42` |
| Facts | `calls(web, log).` for those that never change |
| Inputs | the predicates whose facts are given to the engine, in `Program.Inputs`. A predicate that is neither an input nor concluded is refused: a misspelled one would be always empty |
| Recursion | any, including between several predicates |
| Negation | `!answered(S, V)`, and `!answered(S, _)` for "no answer at all" |
| Comparisons | `=`, `!=`, `<`, `<=`, `>`, `>=`. The order is numbers, then symbols, then strings |
| Arithmetic | on integers, one operation at a time: `E = D + 1`, with `+`, `-`, `*`, `/`, `mod` |
| Groups | in the head: `count()`, `sum(X)`, `min(X)`, `max(X)` |
| Comments | from `%` to the end of the line |

A predicate has at most 12 arguments, and a rule 24 variables.

`Compile` checks that each variable gets a value, and that no predicate depends on its own negation. It gives the faults of all the rules at once.

## Arithmetic and groups

How many exploitable vulnerabilities has a service, and how severe is the worst? Which services are within three calls of the outside?

```prolog
risk(S, count(), max(X)) :- exploitable(S, V), severity(V, X).

near(S, 0) :- exposed(S).
near(T, E) :- near(S, D), calls(S, T), E = D + 1, E <= 3.
```

When a vulnerability is answered, `risk` changes for the services that have it, and for them only.

**Groups**

- The other arguments of the head make the groups: here, one per service.
- What is counted is the ways in which the body holds, i.e. the values of all its variables. To count something else, conclude it in a rule of its own first, then count that.
- `_` is refused in the body of a group, since it would not tell whether what it matches counts. Give it a name to count it.
- A group without any value does not exist: there is no count of 0. For the services without risk, use `!risk(S, _, _)`.
- `min` and `max` work on any values, in the order of comparisons.
- Mind that a predicate cannot depend on itself through a group. For the shortest path, conclude distances up to a bound as above, then take the least.
- When a change reaches a group, its results are computed again from its distinct values. A count costs the same whatever the size of the group.

**An operation without result does not hold**: a division by 0, a value that is not an integer, or a result beyond 64 bits. The rule concludes nothing for these values, and there is no error.

**Rules may count for ever**, e.g. `n(K) :- n(J), K = J + 1.` Give them a bound, as `E <= 3` above. Without one, the step ends when its budget is spent, and is undone.

## Rounds

Some rules do need a predicate that depends on its own negation. For instance, what an attacker does at a round makes it lose something at the next one:

```prolog
held(J, P) :- acts(J, P), !lost(J, P).
acts(K, Q) :- held(J, P), move(P, Q), next(J, K), J < K.
lost(K, P) :- acts(J, Q), alarm(Q, P), next(J, K), J < K.
```

`Compile` accepts such predicates when one of their arguments is a round:

- the round of the head is the one of the body, or a later one. The rule then has to say that it is later, since `next` could hold anything: by a condition such as `J < K` or by `K = J + 1`;
- within a round, no predicate depends on itself.

Each conclusion then rests on earlier ones, and the rules have a single meaning. These programs are close to those that LDL++ calls [XY-stratified](https://arxiv.org/abs/cs/0202001) (Section 2.3). The number of rounds is a matter of facts, here those of `next`.

**With `Options.Rounds`, a round may contain a cycle**, as long as it has no negation. For instance, who holds a machine reads at once the tokens that it stores, which open others:

```prolog
held(J, Q) :- held(J, P), reads(P, Q), !lost(J, Q).
```

Each round, from 0 to this last one, then has its own copy of the rules, and nothing is concluded at another. On the attacker [below](#a-word-on-performances), this changes neither the time of a step nor the memory. To compile takes longer: 0.9 ms instead of 0.2 ms, for 5 rounds.

## Rules that come and go

To put a rule in and out while the engine runs, let a fact hold it:

```prolog
exploitable(S, V) :- uses(S, L), vulnerable(L, V), active(rule12).
```

For rules that the engine has never seen, compile the new program and give it the facts of the old engine:

```go
next, err := datalog.Compile(changed, options)
// ...
err = engine.Save(func(f datalog.Fact) error { return next.Insert(f) })
```

`Save` also serves to store the facts, in the format that you like. Conclusions are not saved: the first step of the next engine computes them again.

## Why does it hold?

With `Options.Firings`, `engine.Firings()` tells which rules hold, for which facts, and which ones no longer do. Each gives its conclusion, the facts that it reads, and those whose absence it needs. These are the edges of a graph of derivations, e.g. an attack graph. In a recursive predicate, some justifications may rest on each other: an explanation starts from the inputs.

Firings are changes, as conclusions are: keep them if you need all of them. Give a name to each variable of the rules to explain, as a firing does not tell which values `_` had.

On the attacker [below](#a-word-on-performances), there are 1.02 firings for a conclusion. They add 11 % to the records that the engine keeps. Its memory goes from 82 to 123 MB for 10,000 services, and from 701 to 822 MB for 100,000.

## What does it cost?

`engine.Stats()` describes the last step: the records that it visited, the pairs of records that its joins met, and the keys that they looked for. These numbers are the same on any computer.

`engine.Usage()` gives them for each operator with what it remembers, and tells which predicate, rule and round it is for:

```go
usage, err := engine.Usage()
if err != nil {
	log.Fatal(err)
}
entries, pairs := 0, map[int]int{}
for _, u := range usage {
	entries += u.Entries     // all that the engine keeps
	pairs[u.Rule] += u.Pairs // by rule, for the last step
}
```

A pair may be a part of the body of a rule: a join takes one atom after the other. It may count up to 3 times, when the change of a step is on both sides.

## What you can rely on

**The conclusions are those of the perfect model of the rules**, for the facts that are present. How they came to be, in which order and in how many steps, changes nothing.

The tests make programs and changes at random, and compare each step with an evaluation from the definition. They then compare with other engines: [Mangle](https://codeberg.org/TauCeti/mangle-go), [Soufflé](https://souffle-lang.github.io/), [Z3](https://github.com/Z3Prover/z3) and [clingo](https://potassco.org/clingo/). [CONTRIBUTING.md](CONTRIBUTING.md#tests) tells how.

**A step is whole or nothing**, and its budget bounds the time and memory it takes. See [go-dbsp](https://github.com/cvewatcher/go-dbsp#what-you-can-rely-on).

## What to know before using it

- **Atoms are joined in the order of the rule**, except that one which shares no variable with those before it waits. Put first those that leave few candidates: in `fired(S, J, R) :- held(S, J, P), move(P, Q, R), held(S, J, Q).`, writing `held(S, J, Q)` before `move` would pair all that is held at a round. `engine.Usage()` shows such a rule by its pairs.
- **Load many facts in several steps**, those that are negated first. A single step holds all its changes in memory.
- **Values are never forgotten.** An engine numbers the values it meets, and keeps those of facts that left. If new names keep coming, start a new engine with `Save` from time to time.
- **Several texts make one program**: read each one, and put their rules together.
- An engine is not safe for concurrent use. A step may use several goroutines by itself: see [`Options.Workers`](#several-goroutines).

## A word on performances

The rules of [`internal/platform/platform.dl`](internal/platform/platform.dl) follow an attacker for 5 rounds on a platform: libraries, vulnerabilities, triage, network, groups and roles. Its facts are drawn at random. Go 1.27, one run on one goroutine:

| | 1,000 services | 10,000 services | 100,000 services |
|---|---|---|---|
| Facts | 27,411 | 190,408 | 2,030,367 |
| Load | 0.11 s | 1.2 s | 17 s |
| Memory held | 12 MB | 82 MB | 701 MB |

How long it then takes to follow a change, as the median and the 95th percentile of 500 changes: half of them, then 95 % of them, take less.

| | 1,000 services | 10,000 services | 100,000 services |
|---|---|---|---|
| An answer of the triage | 7 µs, 35 µs | 9 µs, 28 µs | 11 µs, 31 µs |
| A service that loses its foothold | 3 µs, 29 µs | 3 µs, 5 µs | 3 µs, 21 µs |
| A new vulnerability | 0.43 ms, 2.5 ms | 0.84 ms, 5.1 ms | 1.1 ms, 8.3 ms |

What a change costs follows what it alters: a new vulnerability changes many conclusions, an answer few. With `Firings`, the medians of these changes are up to twice as high.

```sh
make bench SERVICES=10000
```

### Several goroutines

`Options.Workers` is how many goroutines a step may use at once. It serves the steps that move many facts, such as a first load:

| 190,408 facts, 2 cores | 1 goroutine | 2 goroutines |
|---|---|---|
| Load | 1.07 s | 0.77 s |
| 1,000 facts replaced | 37 ms | 32 ms |
| 10,000 facts | 210 ms | 165 ms |
| 50,000 facts | 758 ms | 530 ms |

Below some 1,000 records to read at once, a step stays on its goroutine. The conclusions and `Stats` are the same with any number.

### Comparison

The same rules, facts and changes go to other Datalog engines, which must all give the same results. Differential Dataflow is what [DDlog](https://github.com/vmware-archive/differential-datalog) compiled to. [benchmarks/](benchmarks/README.md) tells how, and gives the other cases.

**A change**, on the attack above with 10,000 services. Only this module and Differential Dataflow follow changes: the others start again.

![Time, bytes and allocations of three changes, for each engine](res/benchmarks-changes.svg)

**From scratch**:

![Time, bytes and allocations of three programs evaluated from scratch, for each engine](res/benchmarks-load.svg)

- **When facts change, use this module.** Up to 1,000 facts replaced at once out of 190,000, it is faster than any engine that starts again.
- **For a single evaluation, use Soufflé.** It takes 4 times less time here, and 20 times less memory.
- **For large changes, Differential Dataflow is faster**: both take 31 ms for 1,000 facts at once, then it takes a fifth less time for 10,000 or 50,000, each on one thread. Loading takes it half the time.

What each one takes:

| | This module | Soufflé | Mangle | Z3 | clingo | DDlog |
|---|---|---|---|---|---|---|
| Follows changes of facts | ✓ | | | | | ✓ |
| Negation through [rounds](#rounds) | ✓ | | | | ✓ | |
| `!answered(S, _)` | ✓ | ✓ | | not tried | ✓ | not checked |
| Aggregates, arithmetic | ✓ | ✓ | ✓ | not tried | ✓ | ✓ |
| Justifications of a conclusion | ✓, and their changes | ✓ | ✓ | not tried | not tried | not checked |

Each engine was tried, except DDlog, for which this is what its documentation says, and the justifications of Mangle, which are in its package `provenance`. Z3 and clingo can also grow a program that they have loaded, which is not measured.
