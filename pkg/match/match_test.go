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

func testWorkload() ([]*graph.Instance, []*shapes.Template) {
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
	return instances, templates
}

// Every registered matcher must return identical answers. External
// baseline workers join the race when their interpreter and libraries
// are installed, and are skipped (loudly) when not.
func TestAllMatchersAgree(t *testing.T) {
	t.Setenv("MATCHBOX_BASELINES", "../../baselines")
	instances, templates := testWorkload()
	var matchers []Matcher
	for name, build := range Builders {
		m, err := build(instances)
		if err != nil {
			t.Logf("skipping %s: %v", name, err)
			continue
		}
		if m.Name() != name {
			t.Errorf("builder %q built a matcher named %q", name, m.Name())
		}
		matchers = append(matchers, m)
	}
	if len(matchers) < 3 {
		t.Fatal("expected at least the three native matchers")
	}
	if d := Agreement(matchers, templates); d != 0 {
		t.Fatalf("matchers disagree on %d templates", d)
	}
}

// Stage 1 and stage 2 of the production matcher must agree cell by cell.
func TestStagesAgree(t *testing.T) {
	instances, templates := testWorkload()
	m := NewTwoStage(instances)
	for _, tpl := range templates {
		mask := m.Prune(tpl)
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
	m := NewTwoStage(instances)
	tpl := &shapes.Template{NodeShape: "slot[1](gpu[1])",
		Sig: shapes.Signature{GPUVendor: "nvidia"}}
	got := m.Match(tpl)
	if len(got) != 1 || got[0] != 1 || m.Pruned != 1 || m.Overturn != 0 {
		t.Fatalf("got %v pruned=%d overturn=%d", got, m.Pruned, m.Overturn)
	}
}
