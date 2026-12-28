# Contributing

Issues and pull requests are welcome.

- If necessary, [open an issue](https://github.com/cvewatcher/go-dbsp-datalog/issues/new) first.
- A pull request comes with its tests.
- For a wrong result, the best report is the program and its facts, or the input that a fuzz function wrote under `internal/oracle/testdata/fuzz`.

Please report security issues as [SECURITY.md](SECURITY.md) says.

## How the code holds together

A program is **checked**: its equalities are replaced, each variable has to get a value, and predicates are put in **clusters**, i.e. the strongly connected components of who reads whom.

A cluster that depends on itself becomes a loop of the circuit, with a variable per predicate. The other ones are outside of loops.

**In a cluster that negates itself, one argument is a round** (`rounds`). The loop then settles because each fact rests on facts of an earlier round, or of the same round and an earlier predicate. A loop holds wrong facts for a while, until what they negate arrives. They leave, since nothing can keep them: this is what a cycle within a round would break.

**A rule is a chain of joins** (`body`) on bindings, i.e. arrays with a place per variable. Conditions and negations apply as soon as their variables are known. When nothing reads a variable any longer, a join erases it, so that bindings that only differ there become one.

**A predicate remembers its facts only if it has to** (`once`): when its rules cannot conclude a fact in two ways, a fact comes and goes with its only reason, and there is nothing to count.

**What groups give is computed outside of loops** (`aggregate`), before the cluster that reads it. What the results do not read is dropped before the group is made: a value that is there a thousand times is a single record whose weight is 1000.

**Rules share the memory of what they read in the same way** (`match`, `index`). The indexes of a loop and those outside of it are apart, as go-dbsp asks.

## Tests

Each part is compared with another implementation of the same thing, on inputs that are generated.

| What | Compared with | Where |
|---|---|---|
| The conclusions, after each change | the definition: the [alternating fixpoint](https://doi.org/10.1016/0022-0000(93)90024-Q) of A. Van Gelder, where groups are computed again until they are the same | `internal/oracle` |
| The conclusions of up to 100 rules, after each change | each rule alone, in an engine of its own | `internal/oracle/large.go` |
| The conclusions, at the end | the engines of Mangle, Soufflé, Z3 and clingo | `differential` |
| What is read of a text | the parser of Mangle | `differential` |

**Programs** are drawn as rules, and not as text, for them to have a meaning. A rule for which no fact makes it hold is drawn again, as in [C. Zhang et al.](https://doi.org/10.1145/3649815). Some programs are made to break the conditions on rounds: `Compile` has to refuse those that have no model.

**Many rules** share indexes and loops, and are too slow to evaluate from the definition. Each rule alone shares nothing: when the results differ, the fault is in what rules share. This is the incremental rule evaluation of the same paper, with rounds and with facts that leave. A program that fails is reduced to the rules and facts that the fault needs.

**Texts** come from `differential/grammar.abnf`, the grammar of Mangle, by [go-abnf](https://github.com/pandatix/go-abnf). What Mangle reads has to be read here, all of it, or refused because it is not Datalog. Each sentence of the Datalog part has to be read.

**Faults** are planted in copies of the module, to check that these tests see them. Some are put in the compiler and in the definition at once: only another engine can tell.

Tests are named after what they need: `Test_U_` for unit tests, that run on any computer without network nor files, and `Test_F_` for functional tests, that need other programs. The latter have the build tag `functional`.

```sh
make test          # cases, and programs drawn at random
make differential  # texts and programs, against Mangle
make fuzz          # each fuzz function, 30 seconds (FUZZ_TIME=10m for more)
make functional    # against Soufflé, Z3 and clingo, and planted faults
make bench
```

Z3 only gets the programs without arithmetic nor groups. The programs that may divide by 0 are for clingo alone, as the other engines stop on them.

`make functional` needs `souffle` in the path, and `pip install clingo z3-solver`.

`differential` is a module of its own, for its dependencies to stay out of this one.

When you add something to the rules, start with `internal/oracle`: its definition, then the programs that are drawn. Then change the compiler, break it on purpose, and add the fault to `functional_test.go`.
