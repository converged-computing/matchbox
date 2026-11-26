// Package score grades matched cells and collapses them to priced
// performance frontiers (paper §4.4).
//
// A cell (request x instance) is a verdict VECTOR, one ordered ladder per
// dimension, never a boolean. The collapse to a scalar happens last: each
// degraded rung carries a throughput multiplier (mechanism-derived
// estimates until measurement lands), a request's options become a curve
// — fleet fraction available at each minimum performance level, priced —
// and a dispatch policy is a point chosen on that curve.
//
// Two extension points:
//
//   - Grader: produces the verdict vector for a cell. DemandGrader grades
//     what a jobscript asks for; a grader that joins container-image
//     facts (PTX availability, ISA emulation) implements the same
//     interface.
//   - Policy: chooses a point on the curve. Register new dispatch
//     policies in Policies.
package score

import (
	"math"

	"github.com/converged-computing/matchbox/pkg/caps"
	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

// Rungs per ladder. Zero is always best; rungs marked reserved are graded
// only when container-side facts join.
const (
	ISANative   = 0
	ISAEmulated = 1 // reserved: container-side
	ISAFail     = 2
	GPUNative   = 0
	GPUUpgraded = 1 // capability floor exceeded by a different model
	GPUJIT      = 2 // reserved: container-side PTX
	GPUFail     = 3
	CoresFit    = 0
	CoresSMT    = 1 // request served by SMT threads, not physical cores
	CoresFail   = 2
	MemFit      = 0
	MemFail     = 2
	FabricBest  = 0 // EFA, or single-node (no fabric needed)
	FabricTCP   = 1
	FabricFail  = 2
)

// Multipliers are mechanism-derived throughput estimates per rung.
// They are ESTIMATES until measured; keep them in one place.
var Multipliers = struct {
	GPUUpgraded, CoresSMT, FabricTCP, ISAEmulated float64
}{
	GPUUpgraded: 1.0, // better hardware than requested
	CoresSMT:    0.6,
	FabricTCP:   0.5,
	ISAEmulated: 0.1,
}

// Verdict is one graded cell.
type Verdict struct {
	ISA, GPU, Cores, Mem, Fabric int
	WasteCores, WasteMem         float64 // fraction idle; elastic = 0
}

// Native reports a verdict of 0 on every ladder. An upgraded GPU
// multiplies to 1.0 but is NOT native — that distinction is the
// cost-of-specificity measurement.
func (v Verdict) Native() bool {
	return v.ISA == 0 && v.GPU == 0 && v.Cores == 0 && v.Mem == 0 &&
		v.Fabric == 0
}

// Perf collapses a verdict to its throughput multiplier (0 = infeasible).
func (v Verdict) Perf() float64 {
	if v.ISA >= ISAFail || v.GPU >= GPUFail || v.Cores >= CoresFail ||
		v.Mem >= MemFail || v.Fabric >= FabricFail {
		return 0
	}
	p := 1.0
	if v.GPU == GPUUpgraded {
		p *= Multipliers.GPUUpgraded
	}
	if v.Cores == CoresSMT {
		p *= Multipliers.CoresSMT
	}
	if v.Fabric == FabricTCP {
		p *= Multipliers.FabricTCP
	}
	if v.ISA == ISAEmulated {
		p *= Multipliers.ISAEmulated
	}
	return p
}

// Grader produces the verdict vector for one request on one instance.
type Grader interface {
	Name() string
	Grade(t *shapes.Template, inst *graph.Instance) Verdict
}

// DemandGrader grades what the jobscript asked for, with no knowledge of
// the container image that will run (that join is a different Grader).
type DemandGrader struct{}

// Name implements Grader.
func (DemandGrader) Name() string { return "demand" }

// Grade implements Grader.
func (DemandGrader) Grade(t *shapes.Template, inst *graph.Instance) Verdict {
	f := t.Floors()
	v := Verdict{}

	if t.Sig.Arch != "" && t.Sig.Arch != inst.Arch {
		v.ISA = ISAFail
	}

	if f.GPUs > 0 {
		v.GPU = gradeGPU(t, f, inst)
	}

	switch {
	case f.Cores <= inst.Cores:
		v.Cores = CoresFit
	case f.Cores <= inst.Threads:
		v.Cores = CoresSMT
	default:
		v.Cores = CoresFail
	}
	if !f.CoresElastic && inst.Cores > 0 {
		v.WasteCores = clamp01(1 - float64(f.Cores)/float64(inst.Cores))
	}

	if f.MemoryMiB > inst.MemoryMB { // MiB~MB: documented approximation
		v.Mem = MemFail
	}
	if !f.MemElastic && inst.MemoryMB > 0 {
		v.WasteMem = clamp01(1 - float64(f.MemoryMiB)/float64(inst.MemoryMB))
	}

	switch {
	case t.Sig.Fabric == "required" && !inst.EFA:
		v.Fabric = FabricFail
	case t.Multinode && !inst.EFA:
		v.Fabric = FabricTCP
	}
	return v
}

func gradeGPU(t *shapes.Template, f shapes.Floors, inst *graph.Instance) int {
	usable := 0
	exact := false
	for _, r := range inst.Children {
		if r.Type != "gpu" {
			continue
		}
		if t.Sig.GPUVendor != "" && t.Sig.GPUVendor != "mixed" &&
			r.Vendor != t.Sig.GPUVendor {
			continue
		}
		if t.Sig.GPUFloor != "" {
			if !caps.AtLeast(r.Capability, t.Sig.GPUFloor) {
				continue
			}
			if r.Capability == t.Sig.GPUFloor {
				exact = true
			}
		}
		usable += r.Size
	}
	if usable < f.GPUs {
		return GPUFail
	}
	if t.Sig.GPUFloor != "" && !exact {
		return GPUUpgraded
	}
	return GPUNative
}

func clamp01(x float64) float64 {
	return math.Max(0, math.Min(1, x))
}

// Cell is one feasible, graded, priced (request x instance) pair.
type Cell struct {
	Index    int
	Instance *graph.Instance
	Verdict  Verdict
	Perf     float64
	Waste    float64
}

// Policy chooses one cell as a dispatch decision. Pick returns nil when
// no cell qualifies (for example, nothing priced, or nothing native).
type Policy interface {
	Name() string
	Pick(cells []Cell) *Pick
}

// Policies registers every known dispatch policy by name. Register new
// policies (urgency-weighted cost, quota-aware, ...) here.
var Policies = map[string]Policy{
	"min_cost":   MinCost{},
	"max_native": MaxNative{},
	"min_waste":  MinWaste{},
}

// MinCost picks the cheapest dollars per unit of delivered performance.
type MinCost struct{}

// Name implements Policy.
func (MinCost) Name() string { return "min_cost" }

// Pick implements Policy.
func (MinCost) Pick(cells []Cell) *Pick {
	return pickBest(cells, func(c Cell) bool { return true },
		func(a, b Cell) bool {
			return a.Instance.OnDemandUSD/a.Perf <
				b.Instance.OnDemandUSD/b.Perf
		})
}

// MaxNative picks the cheapest cell that is native on EVERY ladder.
type MaxNative struct{}

// Name implements Policy.
func (MaxNative) Name() string { return "max_native" }

// Pick implements Policy.
func (MaxNative) Pick(cells []Cell) *Pick {
	return pickBest(cells, func(c Cell) bool { return c.Verdict.Native() },
		func(a, b Cell) bool {
			return a.Instance.OnDemandUSD < b.Instance.OnDemandUSD
		})
}

// MinWaste picks the smallest idle fraction, cheapest on ties.
type MinWaste struct{}

// Name implements Policy.
func (MinWaste) Name() string { return "min_waste" }

// Pick implements Policy.
func (MinWaste) Pick(cells []Cell) *Pick {
	return pickBest(cells, func(c Cell) bool { return true },
		func(a, b Cell) bool {
			if a.Waste != b.Waste {
				return a.Waste < b.Waste
			}
			return a.Instance.OnDemandUSD < b.Instance.OnDemandUSD
		})
}

func pickBest(cells []Cell, accept func(Cell) bool,
	better func(a, b Cell) bool) *Pick {
	var chosen *Cell
	for i := range cells {
		c := cells[i]
		if c.Instance.OnDemandUSD == 0 || !accept(c) {
			continue
		}
		if chosen == nil || better(c, *chosen) {
			chosen = &cells[i]
		}
	}
	if chosen == nil {
		return nil
	}
	return &Pick{Instance: chosen.Instance.ID,
		USDHr: chosen.Instance.OnDemandUSD, Perf: chosen.Perf,
		Waste: chosen.Waste, SpotUSD: chosen.Instance.SpotUSD}
}

// CurvePoint is one sample of a priced frontier.
type CurvePoint struct {
	Level      float64 `json:"level"`        // minimum acceptable perf
	Fleet      float64 `json:"fleet"`        // fraction of instances usable
	USDPerPerf float64 `json:"usd_per_perf"` // cheapest $/perf at the level
	Instance   string  `json:"instance,omitempty"`
}

// Pick is one dispatch policy's chosen point.
type Pick struct {
	Instance string  `json:"instance"`
	USDHr    float64 `json:"usd_hr"`
	Perf     float64 `json:"perf"`
	Waste    float64 `json:"waste"`
	SpotUSD  float64 `json:"spot_usd_hr,omitempty"`
}

// Frontier is a request's full priced result.
type Frontier struct {
	TemplateID string           `json:"template_id"`
	Curve      []CurvePoint     `json:"curve"`
	Picks      map[string]*Pick `json:"picks"`
}

// Levels are the frontier sample points.
var Levels = []float64{1.0, 0.9, 0.75, 0.5, 0.25, 0.01}

// Collapse grades a template against every instance with the given
// Grader and collapses to the priced frontier, with one point chosen per
// Policy. Policies that pick nothing are omitted from Picks.
func Collapse(t *shapes.Template, instances []*graph.Instance,
	grader Grader, policies ...Policy) Frontier {
	fr := Frontier{TemplateID: t.ID, Picks: map[string]*Pick{}}
	var cells []Cell
	for i, inst := range instances {
		v := grader.Grade(t, inst)
		if p := v.Perf(); p > 0 {
			cells = append(cells, Cell{i, inst, v, p,
				math.Max(v.WasteCores, v.WasteMem)})
		}
	}

	for _, lev := range Levels {
		pt := CurvePoint{Level: lev, USDPerPerf: math.Inf(1)}
		n := 0
		for _, c := range cells {
			if c.Perf < lev {
				continue
			}
			n++
			if c.Instance.OnDemandUSD > 0 {
				if cpp := c.Instance.OnDemandUSD / c.Perf; cpp < pt.USDPerPerf {
					pt.USDPerPerf = cpp
					pt.Instance = c.Instance.ID
				}
			}
		}
		pt.Fleet = float64(n) / float64(len(instances))
		if math.IsInf(pt.USDPerPerf, 1) {
			pt.USDPerPerf = 0
		}
		fr.Curve = append(fr.Curve, pt)
	}

	for _, p := range policies {
		if pick := p.Pick(cells); pick != nil {
			fr.Picks[p.Name()] = pick
		}
	}
	return fr
}
