package datalog_test

import (
	"flag"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	datalog "github.com/cvewatcher/go-dbsp-datalog"
	"github.com/cvewatcher/go-dbsp-datalog/internal/platform"
)

var (
	services = flag.Int("services", 1000, "size of the platform of the benchmarks")
	rounds   = flag.Int("rounds", 0, "last round of the attacker, or 0 for rounds that only facts bound")
)

func program(b testing.TB) datalog.Program {
	program, err := platform.Program()
	require.NoError(b, err)
	return program
}

// load gives what is negated first, then the rest by parts: a single step would
// need several times the memory.
func load(b testing.TB, p *platform.Platform, o datalog.Options) *datalog.Engine {
	e, err := datalog.Compile(program(b), o)
	require.NoError(b, err)
	apply := func(facts []datalog.Fact) {
		require.NoError(b, e.Insert(facts...))
		require.NoError(b, e.Step(b.Context(), 1<<40, ""))
	}
	first := []string{"answered", "isolated", "unmounted", "denied"}
	var rest []datalog.Fact
	for _, predicate := range first {
		apply(p.Facts[predicate])
	}
	for predicate, facts := range p.Facts {
		if !slices.Contains(first, predicate) {
			rest = append(rest, facts...)
		}
	}
	slices.SortFunc(rest, func(a, b datalog.Fact) int { return a.Args[0].Compare(b.Args[0]) })
	for part := range slices.Chunk(rest, 50_000) {
		apply(part)
	}
	return e
}

func BenchmarkCompile(b *testing.B) {
	p := program(b)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := datalog.Compile(p, datalog.Options{Rounds: *rounds}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoad(b *testing.B) {
	p := platform.New(*services)
	n := 0
	for _, facts := range p.Facts {
		n += len(facts)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var e *datalog.Engine
	for b.Loop() {
		e = load(b, p, datalog.Options{Rounds: *rounds})
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(e)
	runtime.KeepAlive(p)
	b.ReportMetric(float64(n), "facts")
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc))/1e6, "MB-held")
}

// Each change is made, then undone. An operation is one step.
func BenchmarkStep(b *testing.B) {
	p := platform.New(*services)
	for _, firings := range []bool{false, true} {
		e := load(b, p, datalog.Options{Firings: firings, Rounds: *rounds})
		one := func(predicate string) datalog.Fact {
			return p.Facts[predicate][p.Rand.IntN(len(p.Facts[predicate]))]
		}
		service := func() datalog.Value { return platform.Name("service", p.Rand.IntN(*services)) }
		for _, kind := range []struct {
			name   string
			change func() (facts []datalog.Fact, present bool)
		}{
			{"triage", func() ([]datalog.Fact, bool) { return []datalog.Fact{one("answered")}, true }},
			{"publication", func() ([]datalog.Fact, bool) {
				v := datalog.Symbol("cve_new")
				return []datalog.Fact{
					datalog.NewFact("vulnerable", v, platform.Name("library", p.Rand.IntN(max(400, *services/5)))),
					datalog.NewFact("takeover", v),
				}, false
			}},
			{"network", func() ([]datalog.Fact, bool) { return []datalog.Fact{one("connects")}, true }},
			{"rights", func() ([]datalog.Fact, bool) { return []datalog.Fact{one("member")}, true }},
			{"loss", func() ([]datalog.Fact, bool) {
				return []datalog.Fact{datalog.NewFact("loss", datalog.Number(int64(p.Rand.IntN(platform.Rounds+1))), service())}, false
			}},
		} {
			title := kind.name
			if firings {
				title += "/firings"
			}
			b.Run(title, func(b *testing.B) {
				b.ReportAllocs()
				var took []time.Duration
				var facts []datalog.Fact
				var present, back bool
				for b.Loop() {
					if back {
						present = !present
					} else {
						facts, present = kind.change()
					}
					back = !back
					set := e.Insert
					if present {
						set = e.Delete
					}
					start := time.Now()
					if err := set(facts...); err != nil {
						b.Fatal(err)
					}
					if err := e.Step(b.Context(), 1<<40, ""); err != nil {
						b.Fatal(err)
					}
					took = append(took, time.Since(start))
				}
				if back { // leave the platform as it was
					set := e.Delete
					if present {
						set = e.Insert
					}
					require.NoError(b, set(facts...))
				}
				slices.Sort(took)
				b.ReportMetric(float64(took[len(took)/2].Microseconds()), "median-µs")
				b.ReportMetric(float64(took[len(took)*95/100].Microseconds()), "p95-µs")
			})
		}
	}
}
