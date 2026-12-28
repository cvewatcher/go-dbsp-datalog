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
	for _, fault := range []struct{ name, file, old, new string }{
		{"constants are not checked", "rule.go", "c.same < 0 && f[c.at] != c.constant", "false"},
		{"repeated variables are not checked", "rule.go", "c.same >= 0 && f[c.at] != f[c.same]", "false"},
		{"a negated atom is forgotten", "rule.go", "s = p.without(s, a, at)", ""},
		{"_ is a value in a negated atom", "rule.go", "x.variable != -2", "true"},
		{"a condition is forgotten", "rule.go", "s = p.filter(s, w, at)", ""},
		{"an erased variable is still read", "rule.go", "s |= variables([]Term{w.Left, w.Right}, at)", "s |= variables([]Term{w.Left}, at)"},
		{"indexes are shared by all keys", "rule.go", "indexed[F]{facts, fmt.Sprint(by)}", "indexed[F]{facts, \"\"}"},
		{"a derived relation counts derivations", "circuit.go", "if !once(p, l) {", "if false {"},
		{"a firing counts facts", "rule.go", "return dbsp.Distinct(s) //", "break //"},
		{"the fact without cause leaves", "circuit.go", "if err := c.always.Insert(*new(F))", "if err := c.always.Delete(*new(F))"},
		{"a round that stays is an earlier one", "levels.go", "Condition{a, Less, b}", "Condition{a, LessOrEqual, b}"},
		{"a round may read itself", "levels.go", "if a.Predicate == h {\n\t\t\t\t\treturn false\n\t\t\t\t}", ""},
		{"cycles within a round are accepted", "levels.go", "return len(components(c.predicates, next)) == len(c.predicates)", "return true"},
		{"negation within a cycle is not seen", "levels.go", "negates = negates || c.has(a.Predicate)", "_ = a"},
		{"an unknown value is accepted", "check.go", "if !known[t.Variable] {", "if false {"},
		{"two rules that conclude the same fact are said not to", "rule.go", "if !apart(r.Head, c.rules[m].Head) {", "if false && !apart(r.Head, c.rules[m].Head) {"},
		{"a variable that a fact loses is not seen", "rule.go", `v != "" && !slices.Contains(r.Head.Args, Var(v))`, "false && v != \"\""},
		{"an operation is forgotten", "rule.go", "s = p.compute(s, l, known, at)", ""},
		{"an operation without result gives one", "rule.go", "if !ok {\n\t\t\treturn nil", "if false && !ok {\n\t\t\treturn nil"},
		{"a result is not compared with a value that is known", "rule.go", "} else if n != value(x[0], b) {", "} else if false {"},
		{"a round may stay by an operation", "levels.go", "t.Constant.number > 0", "t.Constant.number >= 0"},
		{"a group in a recursion is accepted", "levels.go", "rules[i].Aggregate != nil && ", "false && "},
		{"a group holds everything", "rule.go", "by := only[B](variables(r.Aggregate.By, at))", "by := only[B](0 * variables(r.Aggregate.By, at))"},
		{"a count is of distinct values", "arithmetic.go", "total.Add(&total, big.NewInt(times))", "total.Add(&total, big.NewInt(1))"},
		{"a total is of distinct values", "arithmetic.go", "part.Mul(part, big.NewInt(times))", "part"},
		{"the values of a group are dropped", "rule.go", "variables(slices.Concat(r.Aggregate.By, of), at)", "variables(r.Aggregate.By, at)"},
		{"an input is not saved", "circuit.go", "e.Operator > len(c.inputs)", "e.Operator >= len(c.inputs)"},
	} {
		t.Run(fault.name, func(t *testing.T) {
			plant(t, "./internal/oracle", "Test_U_DrawnPrograms", fault.file, fault.old, fault.new)
		})
	}
}

// Test_F_PlantedFaultsInManyRules has faults that only show with more predicates, or more
// rules, than the small programs have.
func Test_F_PlantedFaultsInManyRules(t *testing.T) {
	for _, fault := range []struct{ name, file, old, new string }{
		{"d1 and d11 share what is matched", "rule.go", "id := fmt.Sprint(a.Predicate, all)", "id := fmt.Sprint(a.Predicate[:2], all)"},
		{"after 60 indexes, any one of the relation serves", "rule.go", "	if p.indexes[id] == nil {", "	if len(p.indexes) > 60 {\n\t\tfor other := range p.indexes {\n\t\t\tif other.facts == facts && len(other.by) == len(id.by) {\n\t\t\t\tid = other\n\t\t\t}\n\t\t}\n\t}\n\tif p.indexes[id] == nil {"},
	} {
		t.Run(fault.name, func(t *testing.T) {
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
	for _, e := range [][3]string{{file, old, replaced}, {"go.mod", "=> ..", "=> " + filepath.Dir(root)}} {
		name := filepath.Join(dir, e[0])
		b, err := os.ReadFile(name)
		require.NoError(t, err)
		require.Equal(t, 1, strings.Count(string(b), e[1]), "%q is not there once", e[1])
		require.NoError(t, os.WriteFile(name, []byte(strings.Replace(string(b), e[1], e[2], 1)), 0o600))
	}
	cmd := exec.Command("go", "test", "-vet=off", "-run", "^"+test+"$", tested)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "not found")
	require.Contains(t, string(out), "--- FAIL: "+test)
	t.Logf("%s", out)
}
