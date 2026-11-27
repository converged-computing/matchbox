// Package match answers "which instances can serve this request?".
//
// Matching algorithms implement Matcher, so experiments can swap and race
// them (see Builders). Two ship with the package:
//
//   - TwoStage, the production matcher: PRUNE with local per-resource
//     predicates evaluated over flat columns of all instances at once,
//     then VERIFY survivors with an exact embedding of the request's
//     per-node tree into the instance's containment subtree. Slots are
//     virtual bundles (Flux semantics) packed into physical pools with
//     integer multiplicities.
//   - Exhaustive, the ablation baseline: exact embedding against every
//     instance, no pruning.
//
// Every Matcher must return the same answer set; Agreement checks that.
package match

import (
	"github.com/converged-computing/matchbox/pkg/caps"
	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

// Matcher is one matching algorithm, bound to a set of instances at
// construction so implementations can precompute whatever they need.
// Match returns the indices (into that instance set) that can serve the
// request, in ascending order.
type Matcher interface {
	Name() string
	Match(t *shapes.Template) []int
}

// Builder constructs a Matcher for an instance set. A builder may fail
// when its algorithm needs something external (a worker process, a
// solver binary) that this machine does not have.
type Builder func(instances []*graph.Instance) (Matcher, error)

// Builders registers every known matching algorithm by name, so commands
// and experiments can select or enumerate them. Register future
// algorithms (other solvers, scheduler adapters) here.
var Builders = map[string]Builder{
	"twostage": func(in []*graph.Instance) (Matcher, error) {
		return NewTwoStage(in), nil
	},
	"exhaustive": func(in []*graph.Instance) (Matcher, error) {
		return NewExhaustive(in), nil
	},
}

// ---------------------------------------------------------------- TwoStage

// TwoStage prunes with columnar local predicates, then exactly verifies
// the survivors. Stats accumulate over Match calls.
type TwoStage struct {
	Instances []*graph.Instance
	Pruned    int // candidates removed by stage 1
	Overturn  int // stage-1 survivors rejected by stage 2
}

// NewTwoStage builds the production two-stage matcher.
func NewTwoStage(instances []*graph.Instance) *TwoStage {
	return &TwoStage{Instances: instances}
}

// Name implements Matcher.
func (m *TwoStage) Name() string { return "twostage" }

// Match implements Matcher.
func (m *TwoStage) Match(t *shapes.Template) []int {
	f := t.Floors()
	var out []int
	for i, inst := range m.Instances {
		if !prune(t, f, inst) {
			m.Pruned++
			continue
		}
		if ok, _ := Embed(t, inst); !ok {
			m.Overturn++
			continue
		}
		out = append(out, i)
	}
	return out
}

// Prune runs only stage 1: a bitmask over instances, true = survives.
func (m *TwoStage) Prune(t *shapes.Template) []bool {
	f := t.Floors()
	out := make([]bool, len(m.Instances))
	for i, inst := range m.Instances {
		out[i] = prune(t, f, inst)
	}
	return out
}

func prune(t *shapes.Template, f shapes.Floors, inst *graph.Instance) bool {
	// SMT threads keep the oversubscribed rung alive; the scorer grades it.
	if f.Cores > inst.Threads {
		return false
	}
	// Template memory is MiB, catalog memory is MB: treated 1:1, the same
	// (documented) approximation the scorer uses.
	if f.MemoryMiB > inst.MemoryMB {
		return false
	}
	if t.Sig.Arch != "" && t.Sig.Arch != inst.Arch {
		return false
	}
	if f.GPUs > 0 {
		if f.GPUs > inst.GPUs {
			return false
		}
		if v := t.Sig.GPUVendor; v != "" && v != "mixed" && !inst.GPUVendors[v] {
			return false
		}
		if t.Sig.GPUFloor != "" && !anyAtLeast(inst.GPUCaps, t.Sig.GPUFloor) {
			return false
		}
	}
	if t.Sig.Fabric == "required" && !inst.EFA {
		return false
	}
	return true
}

func anyAtLeast(have []string, want string) bool {
	for _, h := range have {
		if caps.AtLeast(h, want) {
			return true
		}
	}
	return false
}

// -------------------------------------------------------------- Exhaustive

// Exhaustive embeds against every instance with no pruning: the ablation
// baseline that measures what the prefilter is worth.
type Exhaustive struct {
	Instances []*graph.Instance
}

// NewExhaustive builds the no-pruning baseline matcher.
func NewExhaustive(instances []*graph.Instance) *Exhaustive {
	return &Exhaustive{Instances: instances}
}

// Name implements Matcher.
func (m *Exhaustive) Name() string { return "exhaustive" }

// Match implements Matcher.
func (m *Exhaustive) Match(t *shapes.Template) []int {
	var out []int
	for i, inst := range m.Instances {
		if ok, _ := Embed(t, inst); ok {
			out = append(out, i)
		}
	}
	return out
}

// ------------------------------------------------------------------ Embed

// Reason says which resource an embedding failed on (empty = embedded).
type Reason string

// Embed is the exact stage: embed the request's per-node tree into one
// instance subtree, consuming physical pools with multiplicities.
func Embed(t *shapes.Template, inst *graph.Instance) (bool, Reason) {
	if t.Sig.Arch != "" && t.Sig.Arch != inst.Arch {
		return false, "arch"
	}
	if t.Sig.Fabric == "required" && !inst.EFA {
		return false, "fabric"
	}

	// Pools: every physical child this request's signature accepts.
	var cores, mem, gpus int
	for _, r := range inst.Children {
		switch r.Type {
		case "core":
			tpc := r.ThreadsPerCore
			if tpc == 0 {
				tpc = 1
			}
			cores += r.Size * tpc
		case "memory":
			mem += r.Size
		case "gpu":
			if t.Sig.GPUVendor != "" && t.Sig.GPUVendor != "mixed" &&
				r.Vendor != t.Sig.GPUVendor {
				continue
			}
			if t.Sig.GPUFloor != "" &&
				!caps.AtLeast(r.Capability, t.Sig.GPUFloor) {
				continue
			}
			gpus += r.Size
		}
	}

	f := t.Floors()
	switch {
	case f.Cores > cores:
		return false, "core"
	case f.MemoryMiB > mem:
		return false, "memory"
	case f.GPUs > gpus:
		return false, "gpu"
	}
	return true, ""
}

// -------------------------------------------------------------- Agreement

// Agreement runs every matcher on every template and counts cells where
// any matcher disagrees with the first. Zero disagreements or a bug.
func Agreement(matchers []Matcher, templates []*shapes.Template) int {
	disagree := 0
	for _, t := range templates {
		ref := matchers[0].Match(t)
		for _, m := range matchers[1:] {
			got := m.Match(t)
			if !equalInts(ref, got) {
				disagree++
			}
		}
	}
	return disagree
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
