// Command matchbox matches request templates against the composed cloud
// graph and scores every match as a priced performance frontier.
//
//	matchbox match    -graph cloud-jgf.json -templates templates.jsonl
//	matchbox frontier -graph cloud-jgf.json -templates templates.jsonl \
//	                  -prices topology/prices -out frontiers.jsonl
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/match"
	"github.com/converged-computing/matchbox/pkg/score"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		log.Fatal("usage: matchbox <match|frontier> [flags]")
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	graphPath := fs.String("graph", "cloud-jgf.json", "composed JGF graph")
	templatesPath := fs.String("templates", "templates.jsonl",
		"request templates (JSONL)")
	pricesDir := fs.String("prices", "", "directory of price snapshots")
	out := fs.String("out", "", "output file (frontier: JSONL)")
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
		runMatch(templates, instances)
	case "frontier":
		runFrontier(templates, instances, *out)
	default:
		log.Fatalf("unknown command %q", cmd)
	}
}

func runMatch(templates []*shapes.Template, instances []*graph.Instance) {
	cols := match.NewColumns(instances)
	t0 := time.Now()
	var pruned, survivors, overturned int
	for _, t := range templates {
		r := cols.Match(t)
		pruned += r.Pruned
		overturned += r.Overturn
		survivors += len(r.Survivors)
	}
	elapsed := time.Since(t0)
	pairs := len(templates) * len(instances)
	fmt.Printf("pairs %d: pruned %d (%.1f%%), matched %d, "+
		"exact stage overturned %d\n", pairs, pruned,
		100*float64(pruned)/float64(pairs), survivors, overturned)
	fmt.Printf("prune+verify wall time %s (%.1fM pairs/s)\n", elapsed,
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
	t0 := time.Now()
	for _, t := range templates {
		if err := enc.Encode(score.Collapse(t, instances)); err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("wrote %d frontiers to %s in %s\n", len(templates), out,
		time.Since(t0))
}
