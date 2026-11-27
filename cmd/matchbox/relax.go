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

// relaxStats is what one template gets from the fleet under one
// version of its constraints.
type relaxStats struct {
	Matched   int     `json:"matched"`      // instances with perf > 0
	Native    int     `json:"native"`       // verdict 0 on every ladder
	USDPerf   float64 `json:"usd_per_perf"` // cheapest $/perf-hr, 0 = none priced
	USDNative float64 `json:"usd_native"`   // cheapest native $/perf-hr, 0 = none
}

type relaxRow struct {
	TemplateID string                `json:"template_id"`
	Repos      int                   `json:"n_repos"`
	Sig        shapes.Signature      `json:"sig"`
	Scenarios  map[string]relaxStats `json:"scenarios"`
}

func gradeStats(t *shapes.Template, instances []*graph.Instance) relaxStats {
	var s relaxStats
	grader := score.DemandGrader{}
	for _, inst := range instances {
		v := grader.Grade(t, inst)
		p := v.Perf()
		if p <= 0 {
			continue
		}
		s.Matched++
		if inst.OnDemandUSD > 0 {
			cpp := inst.OnDemandUSD / p
			if s.USDPerf == 0 || cpp < s.USDPerf {
				s.USDPerf = cpp
			}
			if v.Native() && (s.USDNative == 0 || cpp < s.USDNative) {
				s.USDNative = cpp
			}
		}
		if v.Native() {
			s.Native++
		}
	}
	return s
}

// runRelax measures, for every template, what the fleet gives back when
// each constraint is dropped on its own, and when all of them are
// dropped together. The tree is never relaxed, only the signature.
func runRelax(templates []*shapes.Template, instances []*graph.Instance,
	out string) {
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

	t0 := time.Now()
	rows := 0
	for _, t := range templates {
		row := relaxRow{TemplateID: t.ID, Repos: t.Repos, Sig: t.Sig,
			Scenarios: map[string]relaxStats{"base": gradeStats(t, instances)}}
		cumulative := t
		applied := 0
		for _, dim := range shapes.Relaxations {
			if r := t.Relax(dim); r != nil {
				row.Scenarios[dim] = gradeStats(r, instances)
			}
			if r := cumulative.Relax(dim); r != nil {
				cumulative = r
				applied++
			}
		}
		if applied > 0 {
			row.Scenarios["all"] = gradeStats(cumulative, instances)
		}
		if err := enc.Encode(row); err != nil {
			log.Fatal(err)
		}
		rows++
	}
	fmt.Printf("wrote %d relaxation rows to %s in %s\n",
		rows, out, time.Since(t0).Round(time.Millisecond))
}
