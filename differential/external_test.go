//go:build functional

package differential

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
	"github.com/cvewatcher/go-dbsp-datalog/internal/oracle"
)

// flat gives the program with a predicate for what each group holds: other engines count
// the facts of an atom.
func flat(p datalog.Program) datalog.Program {
	n := datalog.Program{Inputs: p.Inputs}
	for i, r := range p.Rules {
		if r.Aggregate != nil {
			body := r
			body.Head, body.Aggregate = datalog.Atom{Predicate: fmt.Sprint("group", i)}, nil
			for _, v := range body.Variables() {
				body.Head.Args = append(body.Head.Args, datalog.Var(v))
			}
			for _, x := range r.Aggregate.Results { // maybe the name of a value that is there
				if x.Of.Variable != "" && !slices.Contains(body.Head.Args, x.Of) {
					body.Head.Args = append(body.Head.Args, x.Of)
				}
			}
			for _, x := range r.Aggregate.By {
				if !slices.Contains(body.Head.Args, x) {
					body.Head.Args = append(body.Head.Args, x)
				}
			}
			n.Rules = append(n.Rules, body)
			r = datalog.Rule{Head: r.Head, Body: []datalog.Atom{body.Head}, Aggregate: r.Aggregate}
		}
		n.Rules = append(n.Rules, r)
	}
	return n
}

func cases(t *testing.T, n uint64, takes func(*Case) bool) (all []*Case) {
	t.Helper()
	for seed := range n {
		c, err := Draw(oracle.Seed(seed))
		require.NoError(t, err)
		if c != nil && takes(c) {
			all = append(all, c)
		}
	}
	return
}

func check(t *testing.T, engine string, c *Case, got []string) {
	t.Helper()
	got = slices.DeleteFunc(got, func(s string) bool { return s[0] != 'd' })
	slices.Sort(got)
	require.Equal(t, strings.Join(c.Conclusions, " "), strings.Join(got, " "), "%s: %v", engine, c)
}

// python gives each input to a script, and returns its answers.
func python(t *testing.T, script string, inputs []any) (answers [][]string) {
	t.Helper()
	var in bytes.Buffer
	for _, x := range inputs {
		require.NoError(t, json.NewEncoder(&in).Encode(x))
	}
	var fault bytes.Buffer
	cmd := exec.Command("python3", "testdata/"+script)
	cmd.Stdin, cmd.Stderr = &in, &fault
	out, err := cmd.Output()
	require.NoError(t, err, fault.String())
	for d := json.NewDecoder(bytes.NewReader(out)); d.More(); {
		var a []string
		require.NoError(t, d.Decode(&a))
		answers = append(answers, a)
	}
	require.Len(t, answers, len(inputs))
	return
}

// Test_F_Clingo compares with an answer set solver, that also takes the programs whose
// predicates depend on their own negation.
func Test_F_Clingo(t *testing.T) {
	all := cases(t, 3000, func(*Case) bool { return true })
	var in []any
	for _, c := range all {
		var b strings.Builder
		for _, r := range flat(c.Program).Rules {
			b.WriteString(strings.ReplaceAll(prolog(r, "", "not ", clingoGroup), "%", "\\") + "\n")
		}
		for _, f := range c.Facts {
			fmt.Fprintf(&b, "%v.\n", f)
		}
		in = append(in, b.String())
	}
	for i, got := range python(t, "clingo_models.py", in) {
		for j := range got {
			got[j] = strings.ReplaceAll(got[j], ",", ", ")
		}
		check(t, "clingo", all[i], got)
	}
	t.Log(len(all), "programs give the same conclusions")
}

// The numbers of Z3 are given as vectors of bits.
var negative = regexp.MustCompile(`-\d`)

func Test_F_Z3(t *testing.T) {
	type rule struct {
		Head      []string
		Body, Not [][]string
		Where     [][3]string
	}
	words := func(all ...datalog.Atom) [][]string {
		out := [][]string{}
		for _, a := range all {
			x := []string{a.Predicate}
			for _, t := range a.Args {
				x = append(x, t.String())
			}
			out = append(out, x)
		}
		return out
	}
	all := cases(t, 3000, func(c *Case) bool {
		return c.Stratified && !c.Computes && !negative.MatchString(c.String())
	})
	var in []any
	for _, c := range all {
		p := struct {
			Arity map[string]int
			Rules []rule
		}{Arity: map[string]int{}}
		rules := slices.Clone(named(c.Program).Rules)
		for _, f := range c.Facts {
			rules = append(rules, datalog.Rule{Head: atom(f)})
		}
		for _, r := range c.Program.Inputs {
			p.Arity[r.Predicate] = r.Arity
		}
		for _, r := range rules {
			p.Arity[r.Head.Predicate] = len(r.Head.Args)
			x := rule{Head: words(r.Head)[0], Body: words(r.Body...), Not: words(r.Not...), Where: [][3]string{}}
			for _, w := range r.Where {
				x.Where = append(x.Where, [3]string{w.Left.String(), string(w.Op), w.Right.String()})
			}
			p.Rules = append(p.Rules, x)
		}
		in = append(in, p)
	}
	for i, got := range python(t, "z3_models.py", in) {
		check(t, "Z3", all[i], got)
	}
	t.Log(len(all), "programs give the same conclusions")
}

// Test_F_Souffle puts several programs in one, each with its own predicates, as Soufflé
// takes more time to start than to compute.
func Test_F_Souffle(t *testing.T) {
	all := cases(t, 3000, func(c *Case) bool { return c.Stratified && !c.Divides })
	for some := range slices.Chunk(all, 50) {
		souffle(t, some)
	}
	t.Log(len(all), "programs give the same conclusions")
}

func souffle(t *testing.T, all []*Case) {
	t.Helper()
	var b strings.Builder
	for i, c := range all {
		prefix := fmt.Sprintf("c%d_", i)
		arity := map[string]int{}
		for _, in := range c.Program.Inputs {
			arity[in.Predicate] = in.Arity
		}
		rules := flat(c.Program).Rules
		for _, r := range rules {
			arity[r.Head.Predicate] = len(r.Head.Args)
		}
		for p, n := range arity {
			var args []string
			for i := range n {
				args = append(args, fmt.Sprintf("x%d:number", i))
			}
			fmt.Fprintf(&b, ".decl %s%s(%s)\n", prefix, p, strings.Join(args, ", "))
			if p[0] == 'd' {
				fmt.Fprintf(&b, ".output %s%s\n", prefix, p)
			}
		}
		for _, r := range rules {
			b.WriteString(prolog(r, prefix, "!", souffleGroup) + "\n")
		}
		for _, f := range c.Facts {
			b.WriteString(prefix + f.String() + ".\n")
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "all.dl")
	require.NoError(t, os.WriteFile(file, []byte(b.String()), 0o600))
	out, err := exec.Command("souffle", "-w", "-D", dir, file).CombinedOutput()
	require.NoError(t, err, "%.2000s", out)
	for i, c := range all {
		var got []string
		files, err := filepath.Glob(filepath.Join(dir, fmt.Sprintf("c%d_*.csv", i)))
		require.NoError(t, err)
		for _, name := range files {
			f, err := os.Open(name)
			require.NoError(t, err)
			_, p, _ := strings.Cut(strings.TrimSuffix(filepath.Base(name), ".csv"), "_")
			for s := bufio.NewScanner(f); s.Scan(); {
				got = append(got, p+"("+strings.ReplaceAll(s.Text(), "\t", ", ")+")")
			}
			_ = f.Close()
		}
		check(t, "Soufflé", c, got)
	}
}

// Test_F_PlantedFaults breaks copies of the module. Those of the first kind are in the parser.
// The others are shared by the compiler and by the oracle of its own tests, which thus
// cannot see them: this is what other engines are for.
func Test_F_PlantedFaults(t *testing.T) {
	type edit struct{ file, old, new string }
	for _, fault := range []struct {
		name, test string
		edits      []edit
	}{
		{"an aggregate is ignored", "Test_U_Grammar", []edit{{"mangle/mangle.go", "c.Transform != nil", "false"}}},
		{"the arguments of an operation are exchanged", "Test_U_Grammar", []edit{{"mangle/mangle.go", "Left: terms[1], Right: terms[2]", "Left: terms[2], Right: terms[1]"}}},
		{"a third argument is ignored", "Test_U_Grammar", []edit{{"mangle/mangle.go", "len(f.Args) != 2", "len(f.Args) < 2"}}},
		{"a second transform is ignored", "Test_U_Grammar", []edit{{"mangle/mangle.go", "t.Next != nil", "false"}}},
		{"a remainder is that of the opposite", "Test_U_Mangle", []edit{
			{"arithmetic.go", "return a % b, true", "return -a % b, true"},
			{"internal/oracle/model.go", "a.Rem(a, b)", "a.Rem(a.Neg(a), b)"},
		}},
		{"the time of a fact is ignored", "Test_U_Grammar", []edit{{"mangle/mangle.go", "c.HeadTime != nil", "false"}}},
		{"bounds are ignored", "Test_U_Grammar", []edit{{"mangle/mangle.go", "len(d.Bounds) > 0 || d.Constraints != nil", "false"}}},
		{"a comparison is read as another", "Test_U_Grammar", []edit{{"mangle/mangle.go", "datalog.GreaterOrEqual", "datalog.Greater"}}},
		{"a comparison is read backwards", "Test_U_Grammar", []edit{{"mangle/mangle.go", "Left: a, Op: op, Right: b", "Left: b, Op: op, Right: a"}}},
		{"a string is read as a name", "Test_U_Grammar", []edit{{"mangle/mangle.go", "datalog.String(x.Symbol)", "datalog.Name(x.Symbol)"}}},
		{"a quote is not escaped", "Test_U_Grammar", []edit{{"program.go", "`\"`, `\\\"`, ", ""}}},
		{"<= is <", "Test_U_Mangle", []edit{
			{"program.go", "return order <= 0", "return order < 0"},
			{"internal/oracle/model.go", "datalog.LessOrEqual: order <= 0", "datalog.LessOrEqual: order < 0"},
		}},
		{"!= is always met", "Test_U_Mangle", []edit{
			{"rule.go", "return value(x[0], b) != value(x[1], b)", "return true"},
			{"internal/oracle/model.go", "datalog.Different: order != 0", "datalog.Different: true"},
		}},
	} {
		t.Run(fault.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.CopyFS(dir, os.DirFS("..")))
			library, err := filepath.Abs("../../go-dbsp")
			require.NoError(t, err)
			edits := append(fault.edits, edit{"differential/go.mod", "../../go-dbsp", library})
			for _, e := range edits {
				name := filepath.Join(dir, e.file)
				b, err := os.ReadFile(name)
				require.NoError(t, err)
				require.Equal(t, 1, strings.Count(string(b), e.old), "%q is not there once", e.old)
				require.NoError(t, os.WriteFile(name, []byte(strings.Replace(string(b), e.old, e.new, 1)), 0o600))
			}
			cmd := exec.Command("go", "test", "-vet=off", "-run", "^"+fault.test+"$", ".")
			cmd.Dir = filepath.Join(dir, "differential")
			out, err := cmd.CombinedOutput()
			require.Error(t, err, "not found")
			require.Contains(t, string(out), "--- FAIL: "+fault.test)
		})
	}
}

func atom(f datalog.Fact) datalog.Atom {
	a := datalog.Atom{Predicate: f.Predicate}
	for _, v := range f.Args {
		a.Args = append(a.Args, datalog.Const(v))
	}
	return a
}

var sign = map[datalog.Arithmetic]string{
	datalog.Sum: "+", datalog.Difference: "-", datalog.Product: "*", datalog.Quotient: "/", datalog.Remainder: "%",
}

var words = map[datalog.Reducer]string{datalog.Count: "count", datalog.Total: "sum", datalog.Least: "min", datalog.Greatest: "max"}

func souffleGroup(x datalog.Result, atom, of, _ string) string {
	if x.Op == datalog.Count {
		of = ""
	}
	return fmt.Sprintf("%s = %s %s : { %s }", x.Variable, words[x.Op], of, atom)
}

func clingoGroup(x datalog.Result, atom, of, all string) string {
	switch {
	case x.Op == datalog.Count && all == "":
		of = "1"
	case x.Op == datalog.Count:
		of = all
	case x.Op == datalog.Total && all != "":
		of += "," + all
	}
	return fmt.Sprintf("%s = #%s { %s : %s }", x.Variable, words[x.Op], of, atom)
}

// prolog writes a rule with a prefix for its predicates, and with this negation.
func prolog(r datalog.Rule, prefix, not string, group func(x datalog.Result, atom, of, all string) string) string {
	var parts []string
	for _, a := range r.Body {
		parts = append(parts, prefix+a.String())
	}
	for _, a := range r.Not {
		parts = append(parts, not+prefix+a.String())
	}
	for _, w := range r.Where {
		parts = append(parts, w.String())
	}
	for _, l := range r.Let {
		parts = append(parts, fmt.Sprintf("%v = %v %s %v", l.Result, l.Left, sign[l.Op], l.Right))
	}
	if r.Aggregate != nil { // the body is a single atom: see flat
		// What makes the group is shared with the rule, and the rest has names of its own
		inside := datalog.Atom{Predicate: prefix + r.Body[0].Predicate}
		var all, same []string
		of := func(t datalog.Term) datalog.Term {
			if t.Variable != "" {
				t.Variable = "I" + t.Variable
			}
			return t
		}
		for _, t := range r.Body[0].Args {
			inside.Args = append(inside.Args, of(t))
			all = append(all, of(t).Variable)
			if slices.Contains(r.Aggregate.By, t) {
				same = append(same, fmt.Sprintf(", %v = %v", of(t), t))
			}
		}
		for _, x := range r.Aggregate.Results {
			parts = append(parts, group(x, inside.String()+strings.Join(same, ""), of(x.Of).String(), strings.Join(all, ",")))
		}
	}
	if parts == nil {
		return prefix + r.Head.String() + "."
	}
	return prefix + r.Head.String() + " :- " + strings.Join(parts, ", ") + "."
}
