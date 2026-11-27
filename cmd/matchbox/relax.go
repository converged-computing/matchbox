package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/score"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

type relaxRow struct {
	TemplateID string                 `json:"template_id"`
	Repos      int                    `json:"n_repos"`
	Sig        shapes.Signature       `json:"sig"`
	Scenarios  map[string]score.Stats `json:"scenarios"`
}

// runRelax measures, for every template, what the fleet gives back when
// each constraint is dropped on its own, and when all of them are
// dropped together. The tree is never relaxed, only the signature. It
// runs on the compiled quotient: relaxed requests collapse onto a small
// set of grading keys, so almost every scenario is a cache hit.
func runRelax(templates []*shapes.Template, instances []*graph.Instance,
	out string, verify bool) {
	if out == "" {
		log.Fatal("-out is required for relax")
	}
	f, err := os.Create(out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	enc := json.NewEncoder(w)

	compiled := score.NewCompiled(instances, score.DemandGrader{})
	stats := func(t *shapes.Template) score.Stats {
		if verify {
			naive := score.GradeStats(t, instances, score.DemandGrader{})
			if got := compiled.Stats(t); got != naive {
				log.Fatalf("VERIFY FAILED %s: compiled %+v naive %+v",
					t.ID, got, naive)
			}
		}
		return compiled.Stats(t)
	}

	t0 := time.Now()
	rows := 0
	for _, t := range templates {
		row := relaxRow{TemplateID: t.ID, Repos: t.Repos, Sig: t.Sig,
			Scenarios: map[string]score.Stats{"base": stats(t)}}
		cumulative := t
		applied := 0
		for _, dim := range shapes.Relaxations {
			if r := t.Relax(dim); r != nil {
				row.Scenarios[dim] = stats(r)
			}
			if r := cumulative.Relax(dim); r != nil {
				cumulative = r
				applied++
			}
		}
		if applied > 0 {
			row.Scenarios["all"] = stats(cumulative)
		}
		if err := enc.Encode(row); err != nil {
			log.Fatal(err)
		}
		rows++
	}
	fmt.Printf("wrote %d relaxation rows to %s in %s\n",
		rows, out, time.Since(t0).Round(time.Millisecond))
	fmt.Printf("quotient: %d scenario evaluations answered by %d unique "+
		"demand keys x %d classes\n", compiled.Requests, compiled.Keys,
		len(compiled.Classes))
	if verify {
		fmt.Println("verify: compiled == naive on every scenario")
	}
}
