# Reporting Security Issues

Please report any security issue to rhizophora-sec@protonmail.com.

We will assess the risk, and make a fix available before we publish an advisory.

The last released version receives the fixes.

## What the library protects from, and what stays with you

It trusts the rules, and does not trust the facts: they may come from systems that an attacker partly controls.

| What a hostile fact can attempt | Answer |
|---|---|
| Be read as something else, e.g. a string as a name | Values keep their kind, and are never read as rules |
| A predicate that is concluded, or a wrong number of arguments | Refused with `ErrFact` |
| A join that explodes | The budget of the step, which also bounds the memory that it adds |

These are yours:

- **Who writes the rules.** The parser may take long on a text that is made for it, and a rule can conclude anything.
- **The size of what you insert.** Values stay in memory for the life of the engine.
- **The right to give facts.** A fact that makes a negated atom hold also makes conclusions leave, e.g. an answer of the triage.


## Verifying a release

Each release comes with a SBOM, and with a [SLSA](https://slsa.dev) provenance that [`slsa-verifier`](https://github.com/slsa-framework/slsa-verifier) checks:

```sh
slsa-verifier verify-artifact --provenance-path multiple.intoto.jsonl \
  --source-uri github.com/rhizophora/go-dbsp-datalog --source-tag <tag> go-dbsp-datalog-<version>.tar.gz
```

## Referring to this repository

To refer to this repository using a CPE v2.3, please use `cpe:2.3:a:rhizophora:go-dbsp-datalog:*:*:*:*:*:*:*:*` with the `version` set to the tag you are using.

