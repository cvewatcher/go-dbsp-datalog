// Command benchmarks gives the same programs and the same changes to several Datalog
// engines. See README.md.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var engines = []string{"datalog", "differential", "scratch", "mangle", "souffle-compiled", "souffle", "z3", "clingo"}

func main() {
	only := flag.String("only", ".", "cases to run, as a regular expression")
	names := flag.String("engines", ".", "engines to run, as a regular expression")
	changes := flag.Int("changes", 50, "changes of each event")
	out := flag.String("o", "results.txt", "file of results, in the format of the benchmarks of Go")
	times := flag.Int("times", 3, "runs of each engine on each case")
	child := flag.String("run", "", "runs an engine in Go on the only case, for the command itself")
	flag.Parse()

	all := cases("..", *changes)
	if *child != "" {
		run := map[string]func(*Case) Run{"datalog": maintained, "scratch": scratch, "mangle": mangleEngine}[*child]
		for _, c := range all {
			if c.Name == *only {
				must(json.NewEncoder(os.Stdout).Encode(run(c)))
			}
		}
		return
	}

	work, err := os.MkdirTemp("", "datalog")
	must(err)
	defer func() { _ = os.RemoveAll(work) }()
	shim := filepath.Join(work, "malloc.so")
	if b, err := exec.Command("cc", "-O2", "-shared", "-fPIC", "-o", shim, "shim/malloc.c").CombinedOutput(); err != nil { // #nosec G204
		log.Fatalf("%v: %s", err, b)
	}
	results, err := os.Create(*out) // #nosec G304 -- chosen by who runs it
	must(err)
	filter, some := regexp.MustCompile(*only), regexp.MustCompile("^("+*names+")")
	for _, c := range all {
		if !filter.MatchString(c.Name) {
			continue
		}
		rules := len(c.Program.Rules)
		fmt.Printf("\n%s: %d rules, %d facts\n", c.Name, rules, len(c.Steps[0].Insert))
		var want []Measure
		for _, engine := range engines {
			if !some.MatchString(engine) {
				continue
			}
			dir := filepath.Join(work, engine)
			_ = os.RemoveAll(dir)
			must(os.Mkdir(dir, 0o750))
			var r Run
			for range *times {
				one, fault := start(c, engine, dir, shim, *changes)
				if err = fault; err != nil {
					break
				}
				if want == nil {
					want = one.Measures
				}
				agree(c, engine, want, one.Measures)
				r = merge([]Run{r, one})
			}
			if err != nil {
				fmt.Printf("  %-17s %v\n", engine, err)
				_, _ = fmt.Fprintf(results, "# %s/engine=%s: %q\n", c.Name, engine, err.Error())
				continue
			}
			print(c, engine, r, results)
		}
	}
	must(results.Close())
}

func start(c *Case, engine, dir, shim string, changes int) (r Run, err error) {
	switch engine {
	case "differential":
		return differential(c, dir)
	case "souffle", "souffle-compiled":
		return souffle(c, dir, shim, engine != "souffle")
	case "z3":
		return z3(c, dir, shim)
	case "clingo":
		return clingo(c, dir, shim)
	}
	self, err := os.Executable()
	if err != nil {
		return r, err
	}
	_, _, out, err := process("", self, "-run", engine, "-only", c.Name, "-changes", fmt.Sprint(changes))
	if err == nil {
		err = json.Unmarshal(out, &r)
	}
	return r, err
}

// agree stops everything when two engines do not hold the same facts after a step.
func agree(c *Case, engine string, want, got []Measure) {
	steps := c.some()
	for i, step := range steps {
		at := func(all []Measure) Measure {
			if len(all) == len(steps) {
				return all[i]
			}
			return all[step]
		}
		if w, g := at(want), at(got); w.Size != g.Size || w.Digest != g.Digest {
			log.Fatalf("%s, %s, step %d: %d facts instead of %d", c.Name, engine, step, g.Size, w.Size)
		}
	}
	for i := range min(len(want), len(got)) {
		if len(want) == len(got) && want[i].Digest != got[i].Digest {
			log.Fatalf("%s, %s, step %d: another result", c.Name, engine, i)
		}
	}
}

func print(c *Case, engine string, r Run, results *os.File) {
	fmt.Printf("  %-17s", engine)
	var events []string
	for _, m := range r.Measures {
		if !slices.Contains(events, m.Event) {
			events = append(events, m.Event)
		}
	}
	for _, event := range events {
		var times []time.Duration
		var bytes, allocations []int64
		for _, m := range r.Measures {
			if m.Event == event {
				times, bytes, allocations = append(times, m.Time), append(bytes, m.Bytes), append(allocations, m.Allocations)
			}
		}
		t, b, a := median(times), median(bytes), median(allocations)
		fmt.Printf(" %s %v %dB %d;", event, t, b, a)
		_, err := fmt.Fprintf(results, "Benchmark%s/event=%s/engine=%s %d %d ns/op %d B/op %d allocs/op\n", strings.ToUpper(c.Name[:1])+c.Name[1:], event, engine, len(times), t.Nanoseconds(), b, a)
		must(err)
	}
	fmt.Printf(" held %d MB, peak %d MB\n", r.Held>>20, r.Peak>>20)
	_, err := fmt.Fprintf(results, "# %s/engine=%s: held %d, peak %d\n", c.Name, engine, r.Held, r.Peak)
	must(err)
}

func median[T int64 | time.Duration](all []T) T {
	all = slices.Clone(all)
	slices.Sort(all)
	return all[len(all)/2]
}
