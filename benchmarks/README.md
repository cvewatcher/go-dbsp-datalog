# Comparison with other engines

The same programs and changes go to several engines. This is its own module, for the library to stay without their dependencies.

```sh
make campaign   # from the root: about 2 hours
make plot       # the figures of the README, in res/
go run . -engines 'datalog|souffle' -only 'attack/services=1000$'   # from here
```

It needs `souffle`, `z3`, a C compiler, Python with `pip install clingo`, and Rust. An engine that is missing is reported, and the others go on. Results are in the format of the benchmarks of Go, for [`benchstat`](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat). Those of the README are in `results/`: `datalog`, `differential` and `scratch` ran on 28 December 2026, and the others the day before, on the same machine.

| Engine | Conditions |
|---|---|
| `datalog` | this module, that goes from a step to the next |
| `differential` | Differential Dataflow 0.26, one worker. `rust/` compiles the same rules to it, with an arrangement by relation and key that rules share |
| `scratch` | this module, with a new engine for each step |
| `souffle`, `souffle-compiled` | Soufflé 2.5, one thread. The 10 to 20 seconds that it takes to compile a program are not counted |
| `mangle` | the engine of Mangle, with its indexed store. Reading the rules is not counted |
| `z3` | the Datalog engine of Z3 5.5 |
| `clingo` | clingo 5.8, from Python |

## The programs

| Case | Rules | Facts | Conclusions that are read |
|---|---|---|---|
| `closure` | 2: which node of a random graph reaches which, with 0.9 or 1.5 links by node | 270, 450 | all |
| `triage` | 3: `programs/triage.dl` | 20,000 and more | exploitable vulnerabilities |
| `attack` | 49: `internal/platform/platform.dl`, with a predicate for each round, as most engines ask for | 27,406 and 190,403 | moves, and what the attacker does |
| `rounds` | 22: the same, with rounds as facts | the same | the same |

A change is followed by the one that undoes it. Small ones are an answer of the triage, a vulnerability, a connection, and an attacker that loses a service. Others take 10, 100 or 1,000 facts at random.

## How it is measured

- **Agreement first.** After a step, engines must hold the same number of facts with the same digest. A single difference stops the campaign.
- **Time**, in Go and in Rust, goes from facts in memory to the change of the result in memory. For the engines that are programs, it is the whole process: it starts, reads the facts and counts the results. That is 3 ms for Soufflé when there is little to do, some 40 ms for clingo, which starts Python, and some 70 ms for Z3.
- **Bytes and allocations** are what `go test -benchmem` counts, for the engines in Go. An allocator that counts gives them in Rust, and `shim/malloc.c` for the processes, which includes their start.
- **The peak of memory** leaves out the facts of the test, in Go and in Rust.
- Values are given by the median of 3 runs, with 30 changes of each kind in each. Z3 has a single run on the largest case.

## What it shows

On `attack` with 10,000 services:

| Engine | From scratch | An answer | A vulnerability | 100 facts | 1,000 facts | Peak of memory |
|---|---|---|---|---|---|---|
| `datalog` | 1.2 s | 0.035 ms | 0.72 ms | 11 ms | 36 ms | 699 MB |
| `differential` | 0.61 s | 0.88 ms | 1.7 ms | 9.8 ms | 33 ms | 148 MB |
| `souffle-compiled` | 0.27 s | 223 ms | 273 ms | 273 ms | 266 ms | 29 MB |
| `souffle` | 0.34 s | 345 ms | 345 ms | 335 ms | 315 ms | 36 MB |
| `clingo` | 1.5 s | 1.5 s | 1.5 s | 1.4 s | 1.4 s | 165 MB |
| `mangle` | 6.3 s | 6.1 s | 6.1 s | 6.1 s | 6.0 s | 985 MB |
| `z3` | 21 s | 22 s | 22 s | 23 s | 24 s | 508 MB |

- **Between changes**, this module holds 68 MB, and Differential Dataflow 107 MB. The peak is that of the first step, which takes all the facts at once: loading by parts lowers it.
- **On `closure`** with 1.5 links by node, cutting a link takes this module 1.8 ms, Differential Dataflow 3.0 ms, and Soufflé 15 ms from scratch. The gap is the smallest here, as a link holds many paths.
- **On `rounds`**, Soufflé, Mangle and Z3 refuse the program. clingo takes 1.5 s, and this module what it takes on `attack`. `rust/` has no comparison, thus no answer.
