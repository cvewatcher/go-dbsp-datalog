package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"codeberg.org/TauCeti/mangle-go/analysis"
	"codeberg.org/TauCeti/mangle-go/ast"
	"codeberg.org/TauCeti/mangle-go/engine"
	"codeberg.org/TauCeti/mangle-go/factstore"
	"codeberg.org/TauCeti/mangle-go/parse"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
)

// Measure is what a step took, and what the engine then holds of the outputs: how many
// facts, and a digest of them.
type Measure struct {
	Event              string
	Time               time.Duration
	Bytes, Allocations int64
	Size               int64
	Digest             uint64
}

// Run is what an engine did on a case.
type Run struct {
	Measures   []Measure
	Held, Peak int64 // bytes, or 0
}

const timeout = 2 * time.Minute

// The digest of a set of facts is the sum of those of its facts. It is also computed in
// rust/src/main.rs.
func (c *Case) digest(predicate string, args []int64) uint64 {
	names, _ := c.arity()
	return mix(uint64(slices.Index(names, predicate)), args) // #nosec G115 -- an index
}

func mix(predicate uint64, args []int64) uint64 {
	z := predicate * 0xD6E8FEB86659FD93
	for i := range 4 {
		var x uint64
		if i < len(args) {
			x = uint64(args[i]) // #nosec G115 -- identifiers
		}
		z = (z ^ x) + 0x9E3779B97F4A7C15
		z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
		z = (z ^ (z >> 27)) * 0x94D049BB133111EB
		z ^= z >> 31
	}
	return z
}

// meter measures a function as go test -benchmem does.
func meter(f func()) (m Measure) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	f()
	m.Time = time.Since(start)
	runtime.ReadMemStats(&after)
	m.Bytes = int64(after.TotalAlloc - before.TotalAlloc) // #nosec G115 -- they grow
	m.Allocations = int64(after.Mallocs - before.Mallocs) // #nosec G115 -- the same
	return
}

func numbers(f datalog.Fact) []int64 {
	args := make([]int64, len(f.Args))
	for i, v := range f.Args {
		args[i] = v.Number()
	}
	return args
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

// inProcess runs an engine in Go. The memory of the case itself is left out.
func inProcess(run func() []Measure) Run {
	debug.FreeOSMemory()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	resident := status("VmRSS:")
	must(os.WriteFile("/proc/self/clear_refs", []byte("5"), 0)) // the peak is counted from here
	r := Run{Measures: run()}
	r.Peak = status("VmHWM:") - resident
	runtime.GC()
	runtime.ReadMemStats(&after)
	r.Held = int64(after.HeapAlloc) - int64(before.HeapAlloc) // #nosec G115
	return r
}

func status(key string) int64 {
	b, err := os.ReadFile("/proc/self/status")
	must(err)
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); f[0] == key {
			n, err := strconv.ParseInt(f[1], 10, 64)
			must(err)
			return n * 1024
		}
	}
	return 0
}

// maintained is this module, which goes from a step to the next.
func maintained(c *Case) Run {
	e, err := datalog.Compile(c.Program, datalog.Options{Outputs: c.Outputs})
	must(err)
	r := inProcess(func() (all []Measure) {
		var size int64
		var digest uint64
		for _, s := range c.Steps {
			type changed struct {
				fact  datalog.Fact
				added bool
			}
			var changes []changed
			m := meter(func() {
				must(e.Insert(s.Insert...))
				must(e.Delete(s.Delete...))
				must(e.Step(context.Background(), 1<<50, ""))
				for f, added := range e.Changes() {
					changes = append(changes, changed{f, added})
				}
			})
			for _, x := range changes {
				if d := c.digest(x.fact.Predicate, numbers(x.fact)); x.added {
					size, digest = size+1, digest+d
				} else {
					size, digest = size-1, digest-d
				}
			}
			m.Event, m.Size, m.Digest = s.Event, size, digest
			all = append(all, m)
		}
		return
	})
	runtime.KeepAlive(e)
	runtime.KeepAlive(c)
	return r
}

// some are the steps after which engines that start from scratch are run: the load, then
// one of each event.
func (c *Case) some() (steps []int) {
	seen := map[string]bool{}
	for i, s := range c.Steps {
		if !seen[s.Event] {
			seen[s.Event] = true
			steps = append(steps, i)
		}
	}
	return
}

// scratch is this module, when a new engine is given all the facts each time.
func scratch(c *Case) Run {
	var all []Run
	for _, i := range c.some() {
		one := *c
		one.Steps = []Step{{Event: c.Steps[i].Event, Insert: c.at(i)}}
		all = append(all, maintained(&one))
	}
	return merge(all)
}

func merge(all []Run) (r Run) {
	for _, x := range all {
		r.Measures = append(r.Measures, x.Measures...)
		r.Held, r.Peak = max(r.Held, x.Held), max(r.Peak, x.Peak)
	}
	return
}

// mangleEngine is the engine of Mangle, with the store that it uses by default. Reading
// and checking the rules is not counted.
func mangleEngine(c *Case) Run {
	var text strings.Builder
	names, arity := c.arity()
	for _, in := range c.Program.Inputs {
		fmt.Fprintf(&text, "Decl %s(%s).\n", in.Predicate, strings.Join([]string{"A", "B", "C", "D"}[:in.Arity], ", "))
	}
	for _, r := range c.Program.Rules {
		text.WriteString(r.String() + "\n")
	}
	unit, err := parse.Unit(strings.NewReader(text.String()))
	must(err)
	p, err := analysis.AnalyzeOneUnit(unit, nil)
	must(err)
	_, _, err = analysis.Stratify(analysis.Program{EdbPredicates: p.EdbPredicates, IdbPredicates: p.IdbPredicates, Rules: p.Rules})
	must(err)
	var all []Run
	for _, i := range c.some() {
		var given []ast.Atom
		for _, f := range c.at(i) {
			a := ast.NewAtom(f.Predicate)
			for _, n := range numbers(f) {
				a.Args = append(a.Args, ast.Number(n))
			}
			a.Predicate.Arity = len(a.Args)
			given = append(given, a)
		}
		all = append(all, inProcess(func() []Measure {
			store := factstore.NewMultiIndexedArrayInMemoryStore()
			m := meter(func() {
				for _, a := range given {
					store.Add(a)
				}
				must(engine.EvalProgram(p, store))
			})
			m.Event = c.Steps[i].Event
			for _, name := range names {
				if !slices.Contains(c.Outputs, name) {
					continue
				}
				must(store.GetFacts(ast.NewQuery(ast.PredicateSym{Symbol: name, Arity: arity[name]}), func(a ast.Atom) error {
					var args []int64
					for _, t := range a.Args {
						args = append(args, t.(ast.Constant).NumValue)
					}
					m.Size, m.Digest = m.Size+1, m.Digest+c.digest(name, args)
					return nil
				}))
			}
			return []Measure{m}
		}))
	}
	return merge(all)
}

// process runs a command. The library, when there is one, counts its allocations and gives
// its peak of memory.
func process(count string, name string, args ...string) (m Measure, peak int64, out []byte, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- chosen below
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	file := ""
	if count != "" {
		file = filepath.Join(filepath.Dir(count), "count.txt")
		cmd.Env = append(os.Environ(), "LD_PRELOAD="+count, "MALLOC_COUNT="+file)
	}
	start := time.Now()
	err = cmd.Run()
	m.Time = time.Since(start)
	if ctx.Err() != nil {
		return m, 0, nil, fmt.Errorf("%s: more than %v", name, timeout)
	}
	if err != nil {
		return m, 0, nil, fmt.Errorf("%s: %w: %.300s%.300s", name, err, stderr.String(), stdout.String())
	}
	if file != "" {
		b, err := os.ReadFile(file) // #nosec G304 -- ours
		if err != nil {
			return m, 0, nil, err
		}
		_, err = fmt.Sscan(string(b), &m.Bytes, &m.Allocations, &peak)
		if err != nil {
			return m, 0, nil, err
		}
	}
	return m, peak, stdout.Bytes(), nil
}

// external runs an engine from scratch in its own process: three times for the time, or once
// when it is long, once more to count its allocations, and once more to read its outputs.
func (c *Case) external(shim string, write func(facts []datalog.Fact) error, command func(outputs bool) []string, read func(out []byte) (int64, uint64, error)) (Run, error) {
	var r Run
	for _, i := range c.some() {
		if err := write(c.at(i)); err != nil {
			return r, err
		}
		cmd := command(false)
		var times []time.Duration
		for range 3 {
			m, _, _, err := process("", cmd[0], cmd[1:]...)
			if err != nil {
				return r, err
			}
			times = append(times, m.Time)
			if m.Time > 10*time.Second {
				break
			}
		}
		slices.Sort(times)
		m, peak, _, err := process(shim, cmd[0], cmd[1:]...)
		if err != nil {
			return r, err
		}
		r.Peak = max(r.Peak, peak)
		m.Time, m.Event = times[len(times)/2], c.Steps[i].Event
		cmd = command(true)
		_, _, out, err := process("", cmd[0], cmd[1:]...)
		if err != nil {
			return r, err
		}
		if m.Size, m.Digest, err = read(out); err != nil {
			return r, err
		}
		r.Measures = append(r.Measures, m)
	}
	return r, nil
}

// souffle interprets the program, or compiles it first, which is not counted.
func souffle(c *Case, dir, shim string, compiled bool) (Run, error) {
	names, arity := c.arity()
	program := func(output string) string {
		var b strings.Builder
		for _, n := range names {
			fmt.Fprintf(&b, ".decl %s(%s)\n", n, strings.Join([]string{"a:number", "b:number", "c:number", "d:number"}[:arity[n]], ", "))
		}
		for _, in := range c.Program.Inputs {
			fmt.Fprintf(&b, ".input %s\n", in.Predicate)
		}
		for _, o := range c.Outputs {
			fmt.Fprintf(&b, "%s %s\n", output, o)
		}
		for _, r := range c.Program.Rules {
			b.WriteString(r.String() + "\n")
		}
		return b.String()
	}
	sizes, outputs := filepath.Join(dir, "sizes.dl"), filepath.Join(dir, "outputs.dl")
	must(os.WriteFile(sizes, []byte(program(".printsize")), 0o600))
	must(os.WriteFile(outputs, []byte(program(".output")), 0o600))
	run := func(file string) []string { return []string{"souffle", "-w", "-F", dir, "-D", dir, file} }
	if compiled {
		if out, err := exec.Command("souffle", "-w", "-o", sizes+".bin", sizes).CombinedOutput(); err != nil { // #nosec G204
			return Run{}, fmt.Errorf("%w: %.500s", err, out)
		}
		interpreted := run
		run = func(file string) []string {
			if file == sizes {
				return []string{sizes + ".bin", "-F", dir, "-D", dir}
			}
			return interpreted(file)
		}
	}
	return c.external(shim, func(facts []datalog.Fact) error {
		text := map[string]*strings.Builder{}
		for _, in := range c.Program.Inputs {
			text[in.Predicate] = &strings.Builder{}
		}
		for _, f := range facts {
			fmt.Fprintln(text[f.Predicate], strings.ReplaceAll(strings.Trim(fmt.Sprint(numbers(f)), "[]"), " ", "\t"))
		}
		for name, b := range text {
			if err := os.WriteFile(filepath.Join(dir, name+".facts"), []byte(b.String()), 0o600); err != nil {
				return err
			}
		}
		return nil
	}, func(out bool) []string {
		if out {
			return run(outputs)
		}
		return run(sizes)
	}, func([]byte) (size int64, digest uint64, err error) {
		for _, o := range c.Outputs {
			b, err := os.ReadFile(filepath.Join(dir, o+".csv")) // #nosec G304 -- ours
			if err != nil {
				return 0, 0, err
			}
			n, d, err := c.table(b, func(f []string) (string, []string) { return o, f })
			if err != nil {
				return 0, 0, err
			}
			size, digest = size+n, digest+d
		}
		return
	})
}

// table reads facts written by line, with tabulations.
func (c *Case) table(b []byte, split func([]string) (string, []string)) (size int64, digest uint64, err error) {
	s := bufio.NewScanner(bytes.NewReader(b))
	for s.Scan() {
		name, fields := split(strings.Split(s.Text(), "\t"))
		args := make([]int64, len(fields))
		for i, x := range fields {
			if args[i], err = strconv.ParseInt(x, 10, 64); err != nil {
				return
			}
		}
		size, digest = size+1, digest+c.digest(name, args)
	}
	return size, digest, s.Err()
}

// clingo includes the start of Python, and its reading of the facts.
func clingo(c *Case, dir, shim string) (Run, error) {
	file, shown := filepath.Join(dir, "program.lp"), filepath.Join(dir, "shown.tsv")
	return c.external(shim, func(facts []datalog.Fact) error {
		var b strings.Builder
		_, arity := c.arity()
		for _, o := range c.Outputs {
			fmt.Fprintf(&b, "#show %s/%d.\n", o, arity[o])
		}
		for _, r := range c.Program.Rules {
			b.WriteString(strings.ReplaceAll(r.String(), "!", "not ") + "\n")
		}
		for _, f := range facts {
			b.WriteString(f.String() + ".\n")
		}
		return os.WriteFile(file, []byte(b.String()), 0o600)
	}, func(out bool) []string {
		if out {
			return []string{"python3", "run_clingo.py", file, shown}
		}
		return []string{"python3", "run_clingo.py", file}
	}, func([]byte) (int64, uint64, error) {
		b, err := os.ReadFile(shown) // #nosec G304 -- ours
		if err != nil {
			return 0, 0, err
		}
		return c.table(b, func(f []string) (string, []string) { return f[0], f[1:] })
	})
}

var valueZ3 = regexp.MustCompile(`#x[0-9a-f]+`)

// z3 answers a single query, on a relation that holds all the outputs.
func z3(c *Case, dir, shim string) (Run, error) {
	file := filepath.Join(dir, "program.smt2")
	names, arity := c.arity()
	return c.external(shim, func(facts []datalog.Fact) error {
		var b strings.Builder
		b.WriteString("(set-option :fp.engine datalog)\n(set-option :fp.print_answer true)\n(define-sort D () (_ BitVec 24))\n")
		for _, n := range names {
			fmt.Fprintf(&b, "(declare-rel %s (%s))\n", n, strings.TrimSpace(strings.Repeat("D ", arity[n])))
		}
		b.WriteString("(declare-rel outputs (D D D D D))\n")
		variables := map[string]bool{}
		fresh := 0
		atom := func(a datalog.Atom) string {
			s := "(" + a.Predicate
			for _, t := range a.Args {
				if t.Variable == "" {
					s += fmt.Sprintf(" #x%06x", t.Constant.Number())
					continue
				}
				v := t.Variable
				if v == datalog.Any {
					v = fmt.Sprint("any", fresh)
					fresh++
				}
				if !variables[v] {
					variables[v] = true
					fmt.Fprintf(&b, "(declare-var %s D)\n", v)
				}
				s += " " + v
			}
			return s + ")"
		}
		rules := slices.Clone(c.Program.Rules)
		for i, o := range c.Outputs {
			head := datalog.Atom{Predicate: "outputs", Args: []datalog.Term{datalog.Const(datalog.Number(int64(i)))}}
			body := datalog.Atom{Predicate: o}
			for j := range 4 {
				if j < arity[o] {
					body.Args = append(body.Args, datalog.Var(fmt.Sprint("O", j)))
					head.Args = append(head.Args, body.Args[j])
				} else {
					head.Args = append(head.Args, datalog.Const(datalog.Number(0)))
				}
			}
			rules = append(rules, datalog.Rule{Head: head, Body: []datalog.Atom{body}})
		}
		for _, r := range rules {
			body := ""
			for _, a := range r.Body {
				body += " " + atom(a)
			}
			for _, a := range r.Not {
				body += " (not " + atom(a) + ")"
			}
			for _, w := range r.Where { // J < K, the only one in these programs
				if w.Op != datalog.Less {
					return fmt.Errorf("%v is not written for Z3", w)
				}
				body += fmt.Sprintf(" (bvult %v %v)", w.Left, w.Right)
			}
			head := atom(r.Head)
			fmt.Fprintf(&b, "(rule (=> (and%s) %s))\n", body, head)
		}
		for _, f := range facts {
			b.WriteString("(rule (" + f.Predicate)
			for _, n := range numbers(f) {
				fmt.Fprintf(&b, " #x%06x", n)
			}
			b.WriteString("))\n")
		}
		b.WriteString("(query outputs)\n")
		return os.WriteFile(file, []byte(b.String()), 0o600)
	}, func(bool) []string { return []string{"z3", file} }, func(out []byte) (size int64, digest uint64, err error) {
		if bytes.Contains(out, []byte("error")) {
			return 0, 0, fmt.Errorf("%.200s", out)
		}
		all := valueZ3.FindAll(out, -1)
		for t := range slices.Chunk(all, 5) {
			var args [5]int64
			for i, x := range t {
				if args[i], err = strconv.ParseInt(string(x[2:]), 16, 64); err != nil {
					return
				}
			}
			o := c.Outputs[args[0]]
			size, digest = size+1, digest+c.digest(o, args[1:1+arity[o]])
		}
		return
	})
}

// differential gives the program, as data, to rust/src/main.rs.
func differential(c *Case, dir string) (r Run, err error) {
	names, _ := c.arity()
	id := func(name string) int { return slices.Index(names, name) }
	var b strings.Builder
	level := c.levels()
	for _, n := range names {
		out := 0
		if slices.Contains(c.Outputs, n) {
			out = 1
		}
		fmt.Fprintln(&b, level[n], out)
	}
	for _, r := range c.Program.Rules {
		if len(r.Where) > 0 {
			return Run{}, errors.New("comparisons are not written in rust/src/main.rs")
		}
		at := map[string]int{}
		fresh := 0
		for _, v := range r.Variables() {
			at[v] = len(at)
		}
		atom := func(a datalog.Atom, not int) string {
			s := fmt.Sprint(id(a.Predicate), " ", not)
			for _, t := range a.Args {
				switch t.Variable {
				case "":
					s += fmt.Sprint(" ", -1-t.Constant.Number())
				case datalog.Any:
					s += fmt.Sprint(" ", len(at)+fresh)
					fresh++
				default:
					s += fmt.Sprint(" ", at[t.Variable])
				}
			}
			return s
		}
		b.WriteString(atom(r.Head, 0))
		for _, a := range r.Body {
			b.WriteString(" ; " + atom(a, 0))
		}
		for _, a := range r.Not {
			b.WriteString(" ; " + atom(a, 1))
		}
		b.WriteString("\n")
	}
	program, steps := filepath.Join(dir, "program"), filepath.Join(dir, "steps")
	must(os.WriteFile(program, []byte(b.String()), 0o600))
	b.Reset()
	for _, s := range c.Steps {
		fmt.Fprintln(&b, "E", s.Event)
		for i, facts := range [][]datalog.Fact{s.Insert, s.Delete} {
			for _, f := range facts {
				fmt.Fprint(&b, id(f.Predicate))
				args := append(numbers(f), 0, 0, 0)[:4]
				for _, n := range args {
					fmt.Fprint(&b, " ", n)
				}
				fmt.Fprintln(&b, "", 1-2*i)
			}
		}
	}
	must(os.WriteFile(steps, []byte(b.String()), 0o600))
	_, _, out, err := process("", "rust/target/release/datalog", program, steps)
	if err != nil {
		return r, err
	}
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		switch f[0] {
		case "held":
			_, err = fmt.Sscan(f[1], &r.Held)
		case "peak":
			_, err = fmt.Sscan(f[1], &r.Peak)
		default:
			m := Measure{Event: f[0]}
			var ns int64
			_, err = fmt.Sscan(strings.Join(f[1:5], " "), &ns, &m.Bytes, &m.Allocations, &m.Size)
			m.Time = time.Duration(ns)
			if err == nil {
				m.Digest, err = strconv.ParseUint(f[5], 16, 64)
			}
			r.Measures = append(r.Measures, m)
		}
		if err != nil {
			return
		}
	}
	return
}

// levels orders the clusters of predicates. An input is at -1.
func (c *Case) levels() map[string]int {
	reads := map[string]map[string]bool{}
	for _, r := range c.Program.Rules {
		h := r.Head.Predicate
		if reads[h] == nil {
			reads[h] = map[string]bool{}
		}
		for _, a := range slices.Concat(r.Body, r.Not) {
			reads[h][a.Predicate] = true
		}
	}
	for again := true; again; {
		again = false
		for _, all := range reads {
			for p := range all {
				for q := range reads[p] {
					again = again || !all[q]
					all[q] = true
				}
			}
		}
	}
	level := map[string]int{}
	for _, in := range c.Program.Inputs {
		level[in.Predicate] = -1
	}
	names, _ := c.arity()
	for next := 0; len(level) < len(names); next++ {
		for _, n := range names {
			ready := reads[n] != nil
			if _, done := level[n]; done {
				continue
			}
			for p := range reads[n] {
				_, done := level[p]
				ready = ready && (done || reads[p][n])
			}
			if !ready {
				continue
			}
			level[n] = next
			for p := range reads[n] {
				if reads[p][n] {
					level[p] = next
				}
			}
			break
		}
	}
	return level
}
