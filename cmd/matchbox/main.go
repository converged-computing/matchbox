// Command matchbox matches request templates against the composed cloud
// graph and scores every match as a priced performance frontier.
//
//	matchbox match    -graph cloud-jgf.json -templates templates.jsonl \
//	                  [-matcher twostage]
//	matchbox frontier -graph cloud-jgf.json -templates templates.jsonl \
//	                  -prices topology/prices -out frontiers.jsonl
//	matchbox relax    -graph cloud-jgf.json -templates templates.jsonl \
//	                  -prices topology/prices -out relax.jsonl
//	matchbox bench    -graph cloud-jgf.json -templates templates.jsonl \
//	                  [-sample 2000]
//
// relax measures what every request gets back (instances, native
// options, dollars) when each of its constraints is dropped, one at a
// time and all together.
//
// bench runs every registered matching algorithm on the same workload,
// reports wall time, and verifies they return identical answers.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/match"
	"github.com/converged-computing/matchbox/pkg/score"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		log.Fatal("usage: matchbox <match|frontier|relax|bench> [flags]")
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	graphPath := fs.String("graph", "cloud-jgf.json", "composed JGF graph")
	templatesPath := fs.String("templates", "templates.jsonl",
		"request templates (JSONL)")
	pricesDir := fs.String("prices", "", "directory of price snapshots")
	out := fs.String("out", "", "output file (frontier, relax: JSONL; match: matched instances per template, JSON)")
	matcherName := fs.String("matcher", "twostage",
		"matching algorithm (see bench for the list)")
	sample := fs.Int("sample", 2000,
		"bench: how many templates to race (0 = all)")
	matchers := fs.String("matchers", "exhaustive,quotient,twostage",
		"bench: comma-separated matchers to race (external baselines: "+
			"duckdb, vf2)")
	verify := fs.Bool("verify", false,
		"frontier/relax: also run the naive per-instance path and require "+
			"exact agreement")
	fs.Parse(args)

	instances, err := graph.Load(*graphPath)
	if err != nil {
		log.Fatalf("graph: %v", err)
	}
	templates, err := shapes.Load(*templatesPath)
	if err != nil {
		log.Fatalf("templates: %v", err)
	}
	if *pricesDir != "" {
		n, err := graph.LoadPrices(*pricesDir, instances)
		if err != nil {
			log.Fatalf("prices: %v", err)
		}
		fmt.Printf("priced %d of %d instances\n", n, len(instances))
	}
	fmt.Printf("%d templates x %d instances\n", len(templates),
		len(instances))

	switch cmd {
	case "match":
		runMatch(templates, instances, *matcherName, *out)
	case "frontier":
		runFrontier(templates, instances, *out, *verify)
	case "relax":
		runRelax(templates, instances, *out, *verify)
	case "bench":
		runBench(templates, instances, *sample, *matchers)
	case "export":
		runExport(templates, instances, *out)
	default:
		log.Fatalf("unknown command %q", cmd)
	}
}

func runMatch(templates []*shapes.Template, instances []*graph.Instance,
	matcherName, out string) {
	build, ok := match.Builders[matcherName]
	if !ok {
		log.Fatalf("unknown matcher %q (have: %v)", matcherName,
			matcherNames())
	}
	m, err := build(instances)
	if err != nil {
		log.Fatal(err)
	}
	t0 := time.Now()
	matched := 0
	// With -out, keep each distinct answer set once and point templates
	// at it: most templates share a set, so the file stays small.
	setIndex := map[string]int{}
	var sets [][]int
	templateSet := map[string]int{}
	for _, t := range templates {
		hit := m.Match(t)
		matched += len(hit)
		if out == "" {
			continue
		}
		key := fmt.Sprint(hit)
		si, ok := setIndex[key]
		if !ok {
			si = len(sets)
			setIndex[key] = si
			if hit == nil {
				hit = []int{}
			}
			sets = append(sets, hit)
		}
		templateSet[t.ID] = si
	}
	elapsed := time.Since(t0)
	if out != "" {
		names := make([]string, len(instances))
		for i, in := range instances {
			names[i] = in.ID
		}
		blob, err := json.Marshal(map[string]any{
			"instances": names, "sets": sets, "template_set": templateSet})
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(out, blob, 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("wrote %d distinct answer sets for %d templates to %s\n",
			len(sets), len(templateSet), out)
	}
	pairs := len(templates) * len(instances)
	fmt.Printf("%s: pairs %d, matched %d", m.Name(), pairs, matched)
	if ts, ok := m.(*match.TwoStage); ok {
		fmt.Printf(", pruned %d (%.1f%%), exact stage overturned %d",
			ts.Pruned, 100*float64(ts.Pruned)/float64(pairs), ts.Overturn)
	}
	fmt.Printf("\nwall time %s (%.1fM pairs/s)\n", elapsed,
		float64(pairs)/elapsed.Seconds()/1e6)
}

// frontierBody is the cached, pre-encoded part of a frontier: every
// template in a grading-key group shares it byte for byte.
type frontierBody struct {
	Curve json.RawMessage `json:"curve"`
	Picks json.RawMessage `json:"picks"`
}

func runFrontier(templates []*shapes.Template,
	instances []*graph.Instance, out string, verify bool) {
	if out == "" {
		log.Fatal("-out is required for frontier")
	}
	f, err := os.Create(out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	enc := json.NewEncoder(w)
	grader := score.DemandGrader{}
	policies := make([]score.Policy, 0, len(score.Policies))
	for _, name := range policyNames() {
		policies = append(policies, score.Policies[name])
	}

	t0 := time.Now()
	compiled := score.NewCompiled(instances, grader, policies...)
	build := time.Since(t0)

	type outRow struct {
		TemplateID string          `json:"template_id"`
		Curve      json.RawMessage `json:"curve"`
		Picks      json.RawMessage `json:"picks"`
	}

	t1 := time.Now()
	// one representative template per demand key, in first-seen order
	keyIdx := map[string]int{}
	var reps []*shapes.Template
	rowKey := make([]int, len(templates))
	for i, t := range templates {
		k := score.GradeKey(t)
		idx, ok := keyIdx[k]
		if !ok {
			idx = len(reps)
			keyIdx[k] = idx
			reps = append(reps, t)
		}
		rowKey[i] = idx
	}

	// collapse + encode each unique key once, in parallel; classes are
	// read-only and representatives are disjoint, so this is race-free
	bodies := make([]frontierBody, len(reps))
	var gradeNS atomic.Int64
	var wg sync.WaitGroup
	work := make(chan int)
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range work {
				tc := time.Now()
				fr := compiled.CollapseNew(reps[idx])
				gradeNS.Add(int64(time.Since(tc)))
				curve, err := json.Marshal(fr.Curve)
				if err != nil {
					log.Fatal(err)
				}
				picks, err := json.Marshal(fr.Picks)
				if err != nil {
					log.Fatal(err)
				}
				bodies[idx] = frontierBody{curve, picks}
			}
		}()
	}
	for idx := range reps {
		work <- idx
	}
	close(work)
	wg.Wait()

	for i, t := range templates {
		b := bodies[rowKey[i]]
		if err := enc.Encode(outRow{t.ID, b.Curve, b.Picks}); err != nil {
			log.Fatal(err)
		}
	}
	total := time.Since(t1)
	fmt.Printf("wrote %d frontiers to %s in %s (grader %s, policies %v)\n",
		len(templates), out, total, grader.Name(), policyNames())
	fmt.Printf("quotient: %d instances -> %d classes, %d templates -> %d "+
		"demand keys (compile %s)\n", len(instances), len(compiled.Classes),
		len(templates), len(reps), build)
	fmt.Printf("new-request latency: %s per frontier, single-threaded "+
		"(grade %d classes + collapse + picks)\n",
		(time.Duration(gradeNS.Load()) /
			time.Duration(len(reps))).Round(time.Nanosecond),
		len(compiled.Classes))

	if verify {
		t2 := time.Now()
		bad := 0
		for _, t := range templates {
			naive := score.Collapse(t, instances, grader, policies...)
			got := compiled.Collapse(t)
			if !frontiersAgree(got, naive) {
				bad++
				if bad <= 3 {
					fmt.Printf("DISAGREE %s\n  compiled %+v\n  naive    %+v\n",
						t.ID, got, naive)
				}
			}
		}
		if bad > 0 {
			log.Fatalf("VERIFY FAILED: %d of %d frontiers disagree",
				bad, len(templates))
		}
		fmt.Printf("verify: compiled == naive on all %d templates "+
			"(naive took %s)\n", len(templates), time.Since(t2))
	}
}

// frontiersAgree compares every number of two frontiers. Instance IDs
// are allowed to differ only where prices tie exactly, so they are not
// compared; everything a consumer computes with is.
func frontiersAgree(a, b score.Frontier) bool {
	if len(a.Curve) != len(b.Curve) || len(a.Picks) != len(b.Picks) {
		return false
	}
	for i := range a.Curve {
		if a.Curve[i].Level != b.Curve[i].Level ||
			a.Curve[i].Fleet != b.Curve[i].Fleet ||
			a.Curve[i].USDPerPerf != b.Curve[i].USDPerPerf {
			return false
		}
	}
	for name, bp := range b.Picks {
		ap := a.Picks[name]
		if ap == nil || ap.USDHr != bp.USDHr || ap.Perf != bp.Perf ||
			ap.Waste != bp.Waste {
			return false
		}
	}
	return true
}

func runBench(templates []*shapes.Template, instances []*graph.Instance,
	sample int, names string) {
	if sample > 0 && sample < len(templates) {
		r := rand.New(rand.NewSource(7))
		r.Shuffle(len(templates), func(i, j int) {
			templates[i], templates[j] = templates[j], templates[i]
		})
		templates = templates[:sample]
		fmt.Printf("racing on a sample of %d templates\n", sample)
	}
	var matchers []match.Matcher
	for _, name := range strings.Split(names, ",") {
		build, ok := match.Builders[strings.TrimSpace(name)]
		if !ok {
			log.Fatalf("unknown matcher %q (have: %v)", name, matcherNames())
		}
		m, err := build(instances)
		if err != nil {
			log.Fatal(err)
		}
		matchers = append(matchers, m)
	}
	for _, m := range matchers {
		t0 := time.Now()
		matched := 0
		for _, t := range templates {
			matched += len(m.Match(t))
		}
		elapsed := time.Since(t0)
		pairs := len(templates) * len(instances)
		fmt.Printf("  %-12s %10s  %6.1fM pairs/s  matched %d\n", m.Name(),
			elapsed.Round(time.Millisecond),
			float64(pairs)/elapsed.Seconds()/1e6, matched)
	}
	if d := match.Agreement(matchers, templates); d != 0 {
		log.Fatalf("MATCHERS DISAGREE on %d templates", d)
	}
	fmt.Println("all matchers agree on every template")
}

// runExport writes the instance set and template floors/signatures in
// the baseline worker wire form, so external experiments (the one-shot
// DuckDB join, other solvers) can consume the exact same match inputs.
func runExport(templates []*shapes.Template, instances []*graph.Instance,
	out string) {
	if out == "" {
		log.Fatal("-out is required for export")
	}
	ip, rp := match.Payloads(instances, templates)
	f, err := os.Create(out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	if err := json.NewEncoder(w).Encode(map[string]any{
		"instances": ip, "templates": rp,
	}); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %d instances and %d templates to %s\n",
		len(ip), len(rp), out)
}

func matcherNames() []string {
	names := make([]string, 0, len(match.Builders))
	for n := range match.Builders {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func policyNames() []string {
	names := make([]string, 0, len(score.Policies))
	for n := range score.Policies {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
