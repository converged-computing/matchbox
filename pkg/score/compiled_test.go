package score

import (
	"testing"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

// a fleet with duplicate resource shapes at different prices, so the
// quotient is nontrivial: 6 instances, 4 classes.
func compiledFleet() []*graph.Instance {
	a := gpuInstance("a100", "8.0", 8, 48, 1<<20)
	a.OnDemandUSD = 32.77
	a2 := gpuInstance("a100-cheaper", "8.0", 8, 48, 1<<20)
	a2.OnDemandUSD = 21.50 // same class as a, cheaper: must be exemplar
	h := gpuInstance("h100", "9.0", 8, 96, 1<<21)
	h.OnDemandUSD = 55.04
	c1 := gpuInstance("cpu", "", 0, 8, 32768)
	c1.OnDemandUSD = 0.34
	c2 := gpuInstance("cpu-twin", "", 0, 8, 32768)
	c2.OnDemandUSD = 0.41 // same class as c1
	un := gpuInstance("unpriced", "", 0, 96, 1<<21)
	return []*graph.Instance{a, a2, h, c1, c2, un}
}

func compiledTemplates() []*shapes.Template {
	return []*shapes.Template{
		{ID: "t1", NodeShape: "slot[*](core[*])"},
		{ID: "t2", NodeShape: "slot[1](core[8],gpu[1])",
			Sig: shapes.Signature{GPUVendor: "nvidia", GPUFloor: "8.0"}},
		{ID: "t3", NodeShape: "slot[1](core[64])", Multinode: true},
		{ID: "t4", NodeShape: "slot[1](core[1])",
			Sig: shapes.Signature{Fabric: "required"}},
	}
}

func allPolicies() []Policy {
	return []Policy{MinCost{}, MaxNative{}, MinWaste{}}
}

func TestCompiledCollapseMatchesNaive(t *testing.T) {
	fleet := compiledFleet()
	c := NewCompiled(fleet, DemandGrader{}, allPolicies()...)
	if len(c.Classes) != 4 {
		t.Fatalf("expected 4 classes of 6 instances, got %d", len(c.Classes))
	}
	for _, tpl := range compiledTemplates() {
		want := Collapse(tpl, fleet, DemandGrader{}, allPolicies()...)
		got := c.Collapse(tpl)
		if got.TemplateID != tpl.ID {
			t.Fatalf("%s: template id %q", tpl.ID, got.TemplateID)
		}
		if len(got.Curve) != len(want.Curve) {
			t.Fatalf("%s: curve length %d vs %d", tpl.ID,
				len(got.Curve), len(want.Curve))
		}
		for i, w := range want.Curve {
			g := got.Curve[i]
			if g.Level != w.Level || g.Fleet != w.Fleet ||
				g.USDPerPerf != w.USDPerPerf {
				t.Errorf("%s curve[%d]: got %+v want %+v", tpl.ID, i, g, w)
			}
		}
		if len(got.Picks) != len(want.Picks) {
			t.Fatalf("%s: picks %v vs %v", tpl.ID, got.Picks, want.Picks)
		}
		for name, w := range want.Picks {
			g := got.Picks[name]
			if g == nil || g.USDHr != w.USDHr || g.Perf != w.Perf ||
				g.Waste != w.Waste {
				t.Errorf("%s pick %s: got %+v want %+v", tpl.ID, name, g, w)
			}
		}
	}
	// a repeated template must come from cache, not recomputation
	before := c.Keys
	c.Collapse(compiledTemplates()[0])
	if c.Keys != before {
		t.Fatal("repeated grading key should hit the cache")
	}
}

func TestCompiledStatsMatchesNaive(t *testing.T) {
	fleet := compiledFleet()
	c := NewCompiled(fleet, DemandGrader{}, allPolicies()...)
	for _, tpl := range compiledTemplates() {
		want := GradeStats(tpl, fleet, DemandGrader{})
		if got := c.Stats(tpl); got != want {
			t.Errorf("%s: compiled %+v naive %+v", tpl.ID, got, want)
		}
	}
	// relaxed variants must agree too (the relax command's workload)
	tpl := &shapes.Template{ID: "p", NodeShape: "slot[1](gpu[1])",
		Sig: shapes.Signature{GPUVendor: "nvidia", GPUFloor: "9.0",
			GPUModelPinned: true}}
	for _, dim := range shapes.Relaxations {
		if r := tpl.Relax(dim); r != nil {
			want := GradeStats(r, fleet, DemandGrader{})
			if got := c.Stats(r); got != want {
				t.Errorf("relax %s: compiled %+v naive %+v", dim, got, want)
			}
		}
	}
}
