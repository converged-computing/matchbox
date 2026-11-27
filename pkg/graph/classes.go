package graph

import (
	"fmt"
	"sort"
	"strings"
)

// Class is one verdict-equivalence class of instances: members that no
// demand-side predicate can tell apart. The class key covers every
// instance field the matching and grading code reads — architecture,
// EFA, and the multiset of core/memory/gpu children — so two members of
// a class receive identical verdicts from every request, and can differ
// only in price. A future Grader that reads a field not in the key must
// extend classKey, or the quotient stops being exact.
type Class struct {
	Exemplar    *Instance // cheapest priced member (earliest on ties)
	ExemplarIdx int       // its index in the instance slice
	Members     []int     // indices into the instance slice, ascending
}

// Classes partitions instances into verdict-equivalence classes in
// first-appearance order. Call it AFTER LoadPrices: every dispatch
// policy tie-breaks through price, so the cheapest member is the only
// one a policy can ever strictly prefer, and it becomes the exemplar.
func Classes(instances []*Instance) []Class {
	index := map[string]int{}
	var out []Class
	for i, inst := range instances {
		k := classKey(inst)
		ci, ok := index[k]
		if !ok {
			ci = len(out)
			index[k] = ci
			out = append(out, Class{Exemplar: inst, ExemplarIdx: i})
		}
		c := &out[ci]
		c.Members = append(c.Members, i)
		if inst.OnDemandUSD > 0 && (c.Exemplar.OnDemandUSD == 0 ||
			inst.OnDemandUSD < c.Exemplar.OnDemandUSD) {
			c.Exemplar, c.ExemplarIdx = inst, i
		}
	}
	return out
}

// ClassOf maps every instance index to its class index.
func ClassOf(instances []*Instance, classes []Class) []int {
	out := make([]int, len(instances))
	for ci, c := range classes {
		for _, i := range c.Members {
			out[i] = ci
		}
	}
	return out
}

func classKey(inst *Instance) string {
	parts := make([]string, 0, len(inst.Children))
	for _, r := range inst.Children {
		switch r.Type {
		case "core":
			parts = append(parts,
				fmt.Sprintf("c%d/%d", r.Size, r.ThreadsPerCore))
		case "memory":
			parts = append(parts, fmt.Sprintf("m%d", r.Size))
		case "gpu":
			parts = append(parts,
				fmt.Sprintf("g%s/%s/%d", r.Vendor, r.Capability, r.Size))
		}
	}
	sort.Strings(parts)
	return inst.Arch + "|" + fmt.Sprint(inst.EFA) + "|" +
		strings.Join(parts, ",")
}
