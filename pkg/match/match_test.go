package match

import (
	"testing"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

func instance(cores, memMB, gpus int, cap string, efa bool) *graph.Instance {
	inst := &graph.Instance{
		ID: "test/i", Arch: "amd64",
		Cores: cores, Threads: cores * 2, MemoryMB: memMB,
		GPUs: gpus, EFA: efa,
		GPUVendors: map[string]bool{},
		Children: []graph.Resource{
			{Type: "core", Size: cores, ThreadsPerCore: 2},
			{Type: "memory", Size: memMB},
		},
	}
	if gpus > 0 {
		inst.GPUCaps = []string{cap}
		inst.GPUVendors["nvidia"] = true
		inst.Children = append(inst.Children, graph.Resource{
			Type: "gpu", Size: gpus, Vendor: "nvidia", Capability: cap})
	}
	if efa {
		inst.Children = append(inst.Children,
			graph.Resource{Type: "nic", Size: 1, EFA: true})
	}
	return inst
}

// Stage 1 and stage 2 must agree on every cell of this grid.
func TestStagesAgree(t *testing.T) {
	instances := []*graph.Instance{
		instance(8, 32768, 0, "", false),
		instance(48, 1<<20, 8, "8.0", true),
		instance(96, 1<<21, 8, "9.0", false),
	}
	templates := []*shapes.Template{
		{NodeShape: "slot[*](core[*])"},
		{NodeShape: "slot[4](core[8],gpu[1])",
			Sig: shapes.Signature{GPUVendor: "nvidia", GPUFloor: "8.0"}},
		{NodeShape: "slot[1](core[64])"},
		{NodeShape: "slot[1](core[1])",
			Sig: shapes.Signature{Fabric: "required"}},
	}
	cols := NewColumns(instances)
	for _, tpl := range templates {
		mask := cols.Prune(tpl)
		for i, inst := range instances {
			exact, why := Embed(tpl, inst)
			if exact != mask[i] {
				t.Errorf("template %q instance %d: prune=%v exact=%v (%s)",
					tpl.NodeShape, i, mask[i], exact, why)
			}
		}
	}
}

func TestMatchCounts(t *testing.T) {
	instances := []*graph.Instance{
		instance(8, 32768, 0, "", false),
		instance(48, 1<<20, 8, "8.0", true),
	}
	cols := NewColumns(instances)
	tpl := &shapes.Template{NodeShape: "slot[1](gpu[1])",
		Sig: shapes.Signature{GPUVendor: "nvidia"}}
	r := cols.Match(tpl)
	if len(r.Survivors) != 1 || r.Pruned != 1 || r.Overturn != 0 {
		t.Fatalf("got %+v", r)
	}
}
