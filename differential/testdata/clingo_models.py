"""Gives the only stable model of each program, that are read by line in JSON."""

import json
import sys

import clingo

for line in sys.stdin:
    control = clingo.Control(["--warn=none", "0"])
    control.add("base", [], json.loads(line))
    control.ground([("base", [])])
    models = []
    with control.solve(yield_=True) as handle:
        for model in handle:
            models.append([str(s) for s in model.symbols(atoms=True)])
    if len(models) != 1:
        sys.exit(f"{line}\nhas {len(models)} stable models")
    print(json.dumps(models[0]))
