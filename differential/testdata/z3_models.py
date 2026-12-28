"""Gives the conclusions of the Datalog engine of Z3 for each program, that are read by
line in JSON: arities, and rules made of a head and of a body."""

import json
import sys
from itertools import product

import z3

DOMAIN = [0, 1, 2, 3, 100, 200]
SORT = z3.BitVecSort(8)
COMPARE = {
    "=": lambda a, b: a == b,
    "!=": lambda a, b: a != b,
    "<": z3.ULT,
    "<=": z3.ULE,
    ">": z3.UGT,
    ">=": z3.UGE,
}

for line in sys.stdin:
    program = json.loads(line)
    fp = z3.Fixedpoint()
    fp.set(engine="datalog")
    relations = {}
    for name, arity in program["Arity"].items():
        relations[name] = z3.Function(name, *[SORT] * arity, z3.BoolSort())
        fp.register_relation(relations[name])
    count = 0

    def term(t):
        global count
        if t == "_":
            count += 1
            t = f"any{count}"
        if t.isdigit():
            return z3.BitVecVal(int(t), SORT)
        v = z3.BitVec(t, SORT)
        fp.declare_var(v)
        return v

    def atom(a):
        return relations[a[0]](*[term(t) for t in a[1:]])

    for rule in program["Rules"]:
        body = [atom(a) for a in rule["Body"]]
        body += [z3.Not(atom(a)) for a in rule["Not"]]
        body += [COMPARE[op](term(a), term(b)) for a, op, b in rule["Where"]]
        fp.rule(atom(rule["Head"]), body)

    found = []
    for name, arity in program["Arity"].items():
        if not name.startswith("d"):
            continue
        args = [z3.BitVec(f"q{i}", SORT) for i in range(arity)]
        for a in args:
            fp.declare_var(a)
        if fp.query(relations[name](*args)) != z3.sat:
            continue
        # Variables of the answer are numbered from the last argument to the first, or from
        # the first: a fact alone tells which
        answer = fp.get_answer()
        for values in product(DOMAIN, repeat=arity):
            bound = [z3.BitVecVal(v, SORT) for v in values]
            if z3.is_true(z3.simplify(z3.substitute_vars(answer, *bound))):
                found.append(f"{name}({', '.join(map(str, values))})")
    print(json.dumps(found))
