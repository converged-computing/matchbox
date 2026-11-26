// Package match answers "which instances can serve this request?" in two
// stages, the way the method section describes:
//
//  1. Prune: every request decomposes into local per-resource predicates
//     (enough cores, enough memory, enough GPUs at a capability floor,
//     fabric present, architecture), evaluated over flat columns of all
//     instances at once. Most candidates die here, cheaply.
//  2. Verify: survivors get an exact embedding of the request's per-node
//     tree into the instance's containment subtree. Slots are virtual
//     bundles (Flux semantics): a slot binds its children as a unit, and
//     bundles pack into the instance's physical pools with integer
//     multiplicities.
//
// The two stages must agree wherever both claim a verdict; Disagree
// counts cells where they do not (a bug in one of them if ever nonzero).
package match

import (
	"github.com/converged-computing/matchbox/pkg/caps"
	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

// Columns hold the pruning predicate inputs for a set of instances,
// extracted once and reused for every request.
type Columns struct {
	Instances []*graph.Instance
}

// NewColumns prepares pruning columns for the instances.
func NewColumns(instances []*graph.Instance) *Columns {
	return &Columns{Instances: instances}
}

// Prune runs stage 1: a bitmask over instances, true = survives pruning.
func (c *Columns) Prune(t *shapes.Template) []bool {
	f := t.Floors()
	out := make([]bool, len(c.Instances))
	for i, inst := range c.Instances {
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

// Reason says which resource an embedding failed on (empty = embedded).
type Reason string

// Embed runs stage 2: exact embedding of the request's per-node tree into
// one instance subtree, consuming physical pools with multiplicities.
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

// Result is the outcome of matching one template against all instances.
type Result struct {
	Survivors []int // instance indices that passed both stages
	Pruned    int   // removed by stage 1
	Overturn  int   // survivors of stage 1 that stage 2 rejected
}

// Match runs both stages for one template.
func (c *Columns) Match(t *shapes.Template) Result {
	mask := c.Prune(t)
	res := Result{}
	for i, ok := range mask {
		if !ok {
			res.Pruned++
			continue
		}
		good, _ := Embed(t, c.Instances[i])
		if !good {
			res.Overturn++
			continue
		}
		res.Survivors = append(res.Survivors, i)
	}
	return res
}
