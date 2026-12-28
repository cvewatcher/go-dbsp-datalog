//go:build functional

package oracle

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Test_F_PlantedFaults breaks copies of the module, and checks that the programs drawn at
// random see it.
func Test_F_PlantedFaults(t *testing.T) {
	var tests = map[string]struct{ file, old, new string }{
		"constants are not checked": {
			file: "rule.go",
			old:  "c.same < 0 && f[c.at] != c.constant",
			new:  "false",
		},
		"repeated variables are not checked": {
			file: "rule.go",
			old:  "c.same >= 0 && f[c.at] != f[c.same]",
			new:  "false",
		},
		"a negated atom is forgotten": {
			file: "rule.go",
			old:  "s = p.without(s, a, at)",
		},
		"_ is a value in a negated atom": {
			file: "rule.go",
			old:  "x.variable != -2",
			new:  "true",
		},
		"a negation counts the facts that it does not tell apart": {
			file: "rule.go",
			old:  "facts, key = dbsp.Distinct(dbsp.Map(facts, key)), func",
			new:  "facts, key = dbsp.Map(facts, key), func",
		},
		"a negation reads the index of a join": {
			file: "rule.go",
			old:  "id.by = \"present \" + id.by",
			new:  "_ = id",
		},
		"a condition is forgotten": {
			file: "rule.go",
			old:  "s = p.filter(s, w, at)",
		},
		"an erased variable is still read": {
			file: "rule.go",
			old:  "s |= variables([]Term{w.Left, w.Right}, at)",
			new:  "s |= variables([]Term{w.Left}, at)",
		},
		"indexes are shared by all keys": {
			file: "rule.go",
			old:  "indexed[F]{facts, fmt.Sprint(by)}",
			new:  "indexed[F]{facts, \"\"}",
		},
		"a derived relation counts derivations": {
			file: "circuit.go",
			old:  "if !once(p, l) {",
			new:  "if false {",
		},
		"a firing counts facts": {
			file: "rule.go",
			old:  "return dbsp.Distinct(s) //",
			new:  "break //",
		},
		"the fact without cause leaves": {
			file: "circuit.go",
			old:  "if err := c.always.Insert(*new(F))",
			new:  "if err := c.always.Delete(*new(F))",
		},
		"a round that stays is an earlier one": {
			file: "levels.go",
			old:  "Condition{a, Less, b}",
			new:  "Condition{a, LessOrEqual, b}",
		},
		"a round may read itself": {
			file: "levels.go",
			old:  "if a.Predicate == h {\n\t\t\t\t\treturn false\n\t\t\t\t}",
		},
		"cycles within a round are accepted": {
			file: "levels.go",
			old:  "return len(components(c.predicates, next)) == len(c.predicates)",
			new:  "return true",
		},
		"negation in a cycle within a round is accepted": {
			file: "levels.go",
			old:  "same(rules[i], a) && part[a.Predicate] == part[rules[i].Head.Predicate]",
			new:  "false && same(rules[i], a) && part[a.Predicate] == part[rules[i].Head.Predicate]",
		},
		"a copy of a round does not read the one before": {
			file: "unroll.go",
			old:  "for before := range k {",
			new:  "for before := range max(0, k-1) {",
		},
		"the last round has no copy": {
			file: "unroll.go",
			old:  "for k := range last + 1 {\n\t\tfor _, i",
			new:  "for k := range last {\n\t\tfor _, i",
		},
		"a round is found by the opposite operation": {
			file: "unroll.go",
			old:  "case l.Op == Sum && known(l.Result, l.Right):\n\t\tvalue, ok = Difference",
			new:  "case l.Op == Sum && known(l.Result, l.Right):\n\t\tvalue, ok = Sum",
		},
		"a condition between rounds is forgotten": {
			file: "unroll.go",
			old:  "never = never || known && !w.met()",
			new:  "never = never || false && !w.met()",
		},
		"a firing tells what holds as what does not": {
			file: "engine.go",
			old:  "for _, a := range r.Not {",
			new:  "for _, a := range r.Body[:min(len(r.Not), len(r.Body))] {",
		},
		"negation within a cycle is not seen": {
			file: "levels.go",
			old:  "c.negates = c.negates || c.has(a.Predicate)",
			new:  "_ = a",
		},
		"an unknown value is accepted": {
			file: "check.go",
			old:  "if !known[t.Variable] {",
			new:  "if false {",
		},
		"two rules that conclude the same fact are said not to": {
			file: "rule.go",
			old:  "if !apart(r.Head, c.run[m].Head) {",
			new:  "if false && !apart(r.Head, c.run[m].Head) {",
		},
		"a variable that a fact loses is not seen": {
			file: "rule.go",
			old:  `v != "" && !slices.Contains(r.Head.Args, Var(v))`,
			new:  "false && v != \"\"",
		},
		"an operation is forgotten": {
			file: "rule.go",
			old:  "s = p.compute(s, l, known, at)",
		},
		"an operation without result gives one": {
			file: "rule.go",
			old:  "if !ok {\n\t\t\treturn nil",
			new:  "if false && !ok {\n\t\t\treturn nil",
		},
		"a result is not compared with a value that is known": {
			file: "rule.go",
			old:  "} else if n != value(x[0], b) {",
			new:  "} else if false {",
		},
		"a round may stay by an operation": {
			file: "levels.go",
			old:  "t.Constant.number > 0",
			new:  "t.Constant.number >= 0",
		},
		"a group in a recursion is accepted": {
			file: "levels.go",
			old:  "rules[i].group != nil && ",
			new:  "false && ",
		},
		"a group holds everything": {
			file: "rule.go",
			old:  "by := only[B](variables(r.group.by, at))",
			new:  "by := only[B](0 * variables(r.group.by, at))",
		},
		"a count is of distinct values": {
			file: "arithmetic.go",
			old:  "total.Add(&total, big.NewInt(times))",
			new:  "total.Add(&total, big.NewInt(1))",
		},
		"a total is of distinct values": {
			file: "arithmetic.go",
			old:  "part.Mul(part, big.NewInt(times))",
			new:  "part",
		},
		"the values of a group are dropped": {
			file: "rule.go",
			old:  "variables(slices.Concat(r.group.by, of), at)",
			new:  "variables(r.group.by, at)",
		},
		"an input is not saved": {
			file: "circuit.go",
			old:  "e.Operator > len(c.inputs)",
			new:  "e.Operator >= len(c.inputs)",
		},
	}
	for name, fault := range tests {
		t.Run(name, func(t *testing.T) {
			plant(t, "./internal/oracle", "Test_U_DrawnPrograms", fault.file, fault.old, fault.new)
		})
	}
}

// Test_F_PlantedFaultsInManyRules has faults that only show with more predicates, or more
// rules, than the small programs have.
func Test_F_PlantedFaultsInManyRules(t *testing.T) {
	var tests = map[string]struct{ file, old, new string }{
		"d1 and d11 share what is matched": {
			file: "rule.go",
			old:  "id := fmt.Sprint(a.Predicate, all)",
			new:  "id := fmt.Sprint(a.Predicate[:2], all)",
		},
		"after 60 indexes, any one of the relation serves": {
			file: "rule.go",
			old:  "	if p.indexes[id] == nil {\n\t\tp.indexes[id] = dbsp.IndexBy(facts, pick",
			new:  "	if len(p.indexes) > 60 {\n\t\tfor other := range p.indexes {\n\t\t\tif other.facts == facts && len(other.by) == len(id.by) {\n\t\t\t\tid = other\n\t\t\t}\n\t\t}\n\t}\n\tif p.indexes[id] == nil {\n\t\tp.indexes[id] = dbsp.IndexBy(facts, pick",
		},
	}
	for name, fault := range tests {
		t.Run(name, func(t *testing.T) {
			plant(t, "./internal/oracle", "Test_U_ManyRules", fault.file, fault.old, fault.new)
		})
	}
}

// Test_F_PlantedFaultsInCases has what programs drawn at random seldom need, and which is
// left to the cases.
func Test_F_PlantedFaultsInCases(t *testing.T) {
	plant(t, ".", "Test_U_RefusedPrograms", "levels.go", "return a.Constant.Compare(b.Constant) < 0", "return true")
}

// plant breaks a copy of the module, and checks that the test fails.
func plant(t *testing.T, tested, test, file, old, replaced string) {
	t.Helper()
	root, err := filepath.Abs("../..")
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.CopyFS(dir, os.DirFS(root)))
	name := filepath.Join(dir, file)
	b, err := os.ReadFile(name)
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(b), old), "%q is not there once", old)
	require.NoError(t, os.WriteFile(name, []byte(strings.Replace(string(b), old, replaced, 1)), 0o600))
	cmd := exec.Command("go", "test", "-vet=off", "-run", "^"+test+"$", tested)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "not found")
	require.Contains(t, string(out), "--- FAIL: "+test)
	t.Logf("%s", out)
}
