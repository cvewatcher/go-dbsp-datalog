"""Evaluates a program from scratch with clingo, and counts what it shows."""

import sys

import clingo

control = clingo.Control(["--warn=none"])
control.load(sys.argv[1])
control.ground([("base", [])])
with control.solve(yield_=True) as handle:
    for model in handle:
        shown = model.symbols(shown=True)
        break
print(len(shown))
if len(sys.argv) > 2:
    with open(sys.argv[2], "w", encoding="utf-8") as f:
        for s in shown:
            print(s.name, *s.arguments, sep="\t", file=f)
