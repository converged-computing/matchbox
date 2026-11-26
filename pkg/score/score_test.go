package score

import (
	"testing"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

func gpuInstance(model, cap string, count, cores, memMB int) *graph.Instance {
	return &graph.Instance{
		ID: "test/" + model, Arch: "amd64",
		Cores: cores, Threads: cores * 2, MemoryMB: memMB,
		GPUs: count, GPUCaps: []string{cap},
		GPUVendors: map[string]bool{"nvidia": true},
		Children: []graph.Resource{
			{Type: "core", Size: cores, ThreadsPerCore: 2},
			{Type: "memory", Size: memMB},
			{Type: "gpu", Size: count, Vendor: "nvidia", Capability: cap},
		},
	}
}

func TestGPULadder(t *testing.T) {
	tpl := &shapes.Template{
		NodeShape: "slot[1](core[8],gpu[1])",
		Sig: shapes.Signature{GPUVendor: "nvidia", GPUFloor: "8.0",
			GPUModelPinned: true},
	}
	cases := []struct {
		inst *graph.Instance
		want int
	}{
		{gpuInstance("a100", "8.0", 8, 48, 1 << 20), GPUNative},
		{gpuInstance("h100", "9.0", 8, 96, 1 << 20), GPUUpgraded},
		{gpuInstance("v100", "7.0", 8, 48, 1 << 20), GPUFail},
	}
	for _, c := range cases {
		if v := (DemandGrader{}).Grade(tpl, c.inst); v.GPU != c.want {
			t.Errorf("%s: gpu rung %d want %d", c.inst.ID, v.GPU, c.want)
		}
	}
}

func TestCoresLadderAndWaste(t *testing.T) {
	tpl := &shapes.Template{NodeShape: "slot[1](core[12])"}
	inst := gpuInstance("x", "8.0", 0, 8, 1<<20) // 8 cores, 16 threads
	v := (DemandGrader{}).Grade(tpl, inst)
	if v.Cores != CoresSMT {
		t.Fatalf("12 cores on 8c/16t should be SMT rung, got %d", v.Cores)
	}
	if p := v.Perf(); p != Multipliers.CoresSMT {
		t.Fatalf("perf %v want %v", p, Multipliers.CoresSMT)
	}

	// elastic request: fits everywhere, contributes no waste
	tpl = &shapes.Template{NodeShape: "slot[*](core[*])"}
	v = (DemandGrader{}).Grade(tpl, inst)
	if v.Cores != CoresFit || v.WasteCores != 0 {
		t.Fatalf("unconstrained request: %+v", v)
	}
}

func TestNativeExcludesUpgraded(t *testing.T) {
	tpl := &shapes.Template{
		NodeShape: "slot[1](gpu[1])",
		Sig:       shapes.Signature{GPUVendor: "nvidia", GPUFloor: "8.6"},
	}
	v := (DemandGrader{}).Grade(tpl, gpuInstance("l4", "8.9", 4, 24, 1<<20))
	if v.Perf() != 1.0 {
		t.Fatalf("upgraded perf should be 1.0, got %v", v.Perf())
	}
	if v.Native() {
		t.Fatal("an upgraded GPU must not count as native")
	}
}

func TestFabricLadder(t *testing.T) {
	tpl := &shapes.Template{NodeShape: "slot[1](core[1])", Multinode: true}
	inst := gpuInstance("x", "", 0, 8, 1<<20)
	if v := (DemandGrader{}).Grade(tpl, inst); v.Fabric != FabricTCP {
		t.Fatalf("multinode without EFA should be TCP rung, got %d", v.Fabric)
	}
	inst.EFA = true
	if v := (DemandGrader{}).Grade(tpl, inst); v.Fabric != FabricBest {
		t.Fatal("EFA should be the best rung")
	}
	tpl.Sig.Fabric = "required"
	inst.EFA = false
	if v := (DemandGrader{}).Grade(tpl, inst); v.Fabric != FabricFail {
		t.Fatal("hard fabric requirement without EFA must fail")
	}
}
