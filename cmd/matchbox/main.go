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
	"sort"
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
	out := fs.String("out", "", "output file (frontier: JSONL)")
	matcherName := fs.String("matcher", "twostage",
		"matching algorithm (see bench for the list)")
	sample := fs.Int("sample", 2000,
		"bench: how many templates to race (0 = all)")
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
		runMatch(templates, instances, *matcherName)
	case "frontier":
		runFrontier(templates, instances, *out)
	case "relax":
		runRelax(templates, instances, *out)
	case "bench":
		runBench(templates, instances, *sample)
	default:
		log.Fatalf("unknown command %q", cmd)
	}
}

func runMatch(templates []*shapes.Template, instances []*graph.Instance,
	matcherName string) {
	build, ok := match.Builders[matcherName]
	if !ok {
		log.Fatalf("unknown matcher %q (have: %v)", matcherName,
			matcherNames())
	}
	m := build(instances)
	t0 := time.Now()
	matched := 0
	for _, t := range templates {
		matched += len(m.Match(t))
	}
	elapsed := time.Since(t0)
	pairs := len(templates) * len(instances)
	fmt.Printf("%s: pairs %d, matched %d", m.Name(), pairs, matched)
	if ts, ok := m.(*match.TwoStage); ok {
		fmt.Printf(", pruned %d (%.1f%%), exact stage overturned %d",
			ts.Pruned, 100*float64(ts.Pruned)/float64(pairs), ts.Overturn)
	}
	fmt.Printf("\nwall time %s (%.1fM pairs/s)\n", elapsed,
		float64(pairs)/elapsed.Seconds()/1e6)
}

func runFrontier(templates []*shapes.Template,
	instances []*graph.Instance, out string) {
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
	for _, t := range templates {
		fr := score.Collapse(t, instances, grader, policies...)
		if err := enc.Encode(fr); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("wrote %d frontiers to %s in %s (grader %s, policies %v)\n",
		len(templates), out, time.Since(t0), grader.Name(), policyNames())
}

func runBench(templates []*shapes.Template, instances []*graph.Instance,
	sample int) {
	if sample > 0 && sample < len(templates) {
		r := rand.New(rand.NewSource(7))
		r.Shuffle(len(templates), func(i, j int) {
			templates[i], templates[j] = templates[j], templates[i]
		})
		templates = templates[:sample]
		fmt.Printf("racing on a sample of %d templates\n", sample)
	}
	var matchers []match.Matcher
	for _, name := range matcherNames() {
		matchers = append(matchers, match.Builders[name](instances))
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
