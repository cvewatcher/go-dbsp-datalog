// Command plot draws the results of a campaign: for each engine, the time, the bytes
// and the allocations that a change takes.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"html"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// workflow is a change of a setup, and what it is called on the figure.
type workflow struct{ title, setup, event string }

const attack = "attack/services=10000"

var figures = map[string][]workflow{
	"changes": {
		{"an answer of the triage", attack, "answer"},
		{"a new vulnerability", attack, "vulnerability"},
		{"1,000 facts, any", attack, "1000-facts"},
	},
	"load": {
		{"closure, 300 nodes", "closure/degree=1.5", "load"},
		{"triage, 10,000 services", "triage/services=10000", "load"},
		{"attack, 10,000 services", attack, "load"},
	},
}

type engine struct{ name, label string }

var engines = []engine{
	{"datalog", "this module"},
	{"differential", "Differential Dataflow"},
	{"souffle-compiled", "Soufflé, compiled"},
	{"souffle", "Soufflé, interpreted"},
	{"mangle", "Mangle"},
	{"z3", "Z3, Datalog engine"},
	{"clingo", "clingo"},
}

type measures [3]float64 // ns/op, B/op, allocs/op

func main() {
	out := flag.String("o", "../res", "directory to write to")
	flag.Parse()
	all := map[string][]measures{}
	for _, path := range flag.Args() {
		if err := read(path, all); err != nil {
			log.Fatal(err)
		}
	}
	for name, list := range figures {
		if err := figure(filepath.Join(*out, "benchmarks-"+name+".svg"), list, all); err != nil {
			log.Fatal(err)
		}
	}
}

// read takes the results of each run.
func read(path string, all map[string][]measures) error {
	f, err := os.Open(path) // #nosec G304 -- chosen by who runs it
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	units := []string{"ns/op", "B/op", "allocs/op"}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		f := strings.Fields(lines.Text())
		if len(f) < 2 || !strings.HasPrefix(f[0], "Benchmark") {
			continue
		}
		var m measures
		for i := 2; i+1 < len(f); i += 2 { // a value, then its unit
			if n := slices.Index(units, f[i+1]); n >= 0 {
				if m[n], err = strconv.ParseFloat(f[i], 64); err != nil {
					return err
				}
			}
		}
		all[f[0]] = append(all[f[0]], m)
	}
	return lines.Err()
}

// find gives the median of an engine over the runs.
func find(w workflow, engine string, all map[string][]measures) (measures, bool) {
	prefix := "Benchmark" + strings.ToUpper(w.setup[:1]) + w.setup[1:] + "/event="
	var values [3][]float64
	for name, list := range all {
		event, ok := strings.CutPrefix(name, prefix)
		if !ok || !strings.HasSuffix(event, "/engine="+engine) {
			continue
		}
		if event, _, _ = strings.Cut(event, "/"); event != w.event {
			continue
		}
		for _, m := range list {
			for i, v := range m {
				values[i] = append(values[i], v)
			}
		}
	}
	if len(values[0]) == 0 {
		return measures{}, false
	}
	var out measures
	for i, v := range values {
		slices.Sort(v)
		out[i] = (v[(len(v)-1)/2] + v[len(v)/2]) / 2
	}
	return out, true
}

// metrics, with the colors of the charts of go-cvss.
var metrics = []struct {
	name, color string
	write       func(v float64) string
}{
	{"ns/op", "#4272c5", duration},
	{"B/op", "#e67f34", func(v float64) string { return scaled(v, []string{"B", "kB", "MB", "GB"}) }},
	{"allocs/op", "#9a9da1", func(v float64) string { return strings.TrimSpace(scaled(v, []string{"", "k", "M"})) }},
}

func duration(ns float64) string { return scaled(ns, []string{"ns", "µs", "ms", "s"}) }

func scaled(v float64, units []string) string {
	i := 0
	for ; v >= 999.5 && i < len(units)-1; i++ {
		v /= 1000
	}
	digits := 0
	if v < 9.95 && i > 0 {
		digits = 1
	}
	return strconv.FormatFloat(v, 'f', digits, 64) + " " + units[i]
}

// Sizes of a figure, in pixels.
const (
	names  = 230 // of the engines, on the left
	panel  = 300
	bar    = 11
	row    = 3*bar + 14
	top    = 62
	bottom = 40
	least  = -4 // exponent of the lowest share of the worst engine that has a length
)

// figure has a panel by workflow. The length of a bar is the logarithm of its share of
// the worst engine, for the three metrics to fit on a scale. Its value is written.
func figure(path string, list []workflow, all map[string][]measures) error {
	results := make([]map[string]measures, len(list))
	present := map[string]bool{}
	for i, w := range list {
		results[i] = map[string]measures{}
		for _, e := range engines {
			if m, ok := find(w, e.name, all); ok {
				results[i][e.name], present[e.name] = m, true
			}
		}
		if len(results[i]) == 0 {
			return fmt.Errorf("no result for %s, %s", w.setup, w.event)
		}
	}
	rows := slices.DeleteFunc(slices.Clone(engines), func(e engine) bool { return !present[e.name] })

	var b strings.Builder
	height := top + row*len(rows) + bottom
	width := names + panel*len(list) + 10
	p := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	p(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" font-family="Helvetica, Arial, sans-serif" font-size="12">`, width, height, width, height)
	p(`<rect width="100%%" height="100%%" fill="#fff"/>`)
	for i, m := range metrics {
		p(`<rect x="%d" y="10" width="11" height="11" fill="%s"/><text x="%d" y="20">%s</text>`, names+i*80, m.color, names+i*80+16, m.name)
	}
	p(`<text x="%d" y="20" fill="#666">share of the worst, log scale: shorter is better</text>`, names+len(metrics)*80+10)
	for i, e := range rows {
		weight := "normal"
		if i == 0 {
			weight = "bold"
		}
		p(`<text x="%d" y="%d" text-anchor="end" font-weight="%s">%s</text>`, names-10, top+row*i+3*bar/2+4, weight, html.EscapeString(e.label))
	}
	const length = panel - 80 // of the longest bar, which leaves room for the values
	for i, w := range list {
		x := names + panel*i
		p(`<text x="%d" y="46" font-size="13" font-weight="bold">%s</text>`, x, html.EscapeString(w.title))
		for exponent := least; exponent <= 0; exponent += 2 {
			at := x + length*(exponent-least)/-least
			p(`<path d="M%d,%dV%d" stroke="#ddd"/><text x="%d" y="%d" fill="#666" text-anchor="middle">%s%%</text>`, at, top-6, height-bottom, at, height-bottom+16,
				strconv.FormatFloat(100*math.Pow10(exponent), 'f', -1, 64))
		}
		var worst measures
		for _, m := range results[i] {
			for k, v := range m {
				worst[k] = max(worst[k], v)
			}
		}
		for j, e := range rows {
			m, ok := results[i][e.name]
			if !ok {
				p(`<text x="%d" y="%d" fill="#666">did not end</text>`, x+4, top+row*j+3*bar/2+4)
				continue
			}
			for k, v := range m {
				share := 0.0
				if v > 0 {
					share = max(0, math.Log10(v/worst[k])/-least+1)
				}
				y := top + row*j + bar*k
				p(`<rect x="%d" y="%d" width="%.1f" height="%d" fill="%s"/><text x="%.1f" y="%d" font-size="10">%s</text>`,
					x, y, max(1, share*length), bar-2, metrics[k].color, float64(x)+max(1, share*length)+4, y+bar-3, metrics[k].write(v))
			}
		}
	}
	p(`</svg>`)
	return os.WriteFile(path, []byte(b.String()), 0o644) // #nosec G306 -- an image to publish
}
