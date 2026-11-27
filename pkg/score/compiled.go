package score

import (
	"fmt"
	"math"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

// GradeKey is the demand-side quotient map: two templates with the same
// key receive identical verdicts from DemandGrader against every
// instance, because the grader reads nothing else of a template. The
// full match relation therefore factors through (GradeKey, class): it
// is a function on the quotient, and everything per-template or
// per-instance is bookkeeping. A Grader that reads more of the template
// must extend this key.
func GradeKey(t *shapes.Template) string {
	f := t.Floors()
	return fmt.Sprintf("%d|%d|%d|%v|%v|%s|%s|%s|%s|%v",
		f.Cores, f.GPUs, f.MemoryMiB, f.CoresElastic, f.MemElastic,
		t.Sig.GPUVendor, t.Sig.GPUFloor, t.Sig.Arch, t.Sig.Fabric,
		t.Multinode)
}

// Compiled is the quotient-compiled scoring engine. Instances collapse
// to verdict-equivalence classes (graph.Classes), templates collapse to
// grading keys, and each unique (key x classes) result is computed once
// and reused. Collapse returns byte-for-byte the same curves and the
// same pick numbers as the naive per-instance Collapse; on exact price
// ties the reported instance ID may be a different, equally-priced
// member.
type Compiled struct {
	Classes  []graph.Class
	Total    int // instances represented (for fleet fractions)
	Grader   Grader
	Policies []Policy

	Requests int // Collapse/Stats calls answered
	Keys     int // unique grading keys computed (cache misses)

	frontiers map[string]*Frontier
	stats     map[string]Stats
}

// NewCompiled builds the engine. Call after LoadPrices (exemplars are
// the cheapest member of each class).
func NewCompiled(instances []*graph.Instance, g Grader,
	policies ...Policy) *Compiled {
	return &Compiled{
		Classes: graph.Classes(instances), Total: len(instances),
		Grader: g, Policies: policies,
		frontiers: map[string]*Frontier{}, stats: map[string]Stats{},
	}
}

// cells grades every class once and returns the feasible exemplar cells
// with each class's member count as its weight.
func (c *Compiled) cells(t *shapes.Template) ([]Cell, []int) {
	var cells []Cell
	var weights []int
	for _, cl := range c.Classes {
		v := c.Grader.Grade(t, cl.Exemplar)
		if p := v.Perf(); p > 0 {
			cells = append(cells, Cell{cl.ExemplarIdx, cl.Exemplar, v, p,
				math.Max(v.WasteCores, v.WasteMem)})
			weights = append(weights, len(cl.Members))
		}
	}
	return cells, weights
}

// CollapseNew computes one frontier directly on the classes with no
// cache interaction: this is the dispatch-path operation for a request
// never seen before. Safe for concurrent use — classes are read-only —
// as long as no two goroutines share a Template (Floors memoizes).
func (c *Compiled) CollapseNew(t *shapes.Template) Frontier {
	fr := c.collapse(t)
	out := *fr
	out.TemplateID = t.ID
	return out
}

// Collapse is the compiled, cached equivalent of score.Collapse.
func (c *Compiled) Collapse(t *shapes.Template) Frontier {
	c.Requests++
	k := GradeKey(t)
	fr, ok := c.frontiers[k]
	if !ok {
		c.Keys++
		fr = c.collapse(t)
		c.frontiers[k] = fr
	}
	out := *fr
	out.TemplateID = t.ID
	return out
}

func (c *Compiled) collapse(t *shapes.Template) *Frontier {
	cells, weights := c.cells(t)
	fr := &Frontier{Picks: map[string]*Pick{}}
	for _, lev := range Levels {
		pt := CurvePoint{Level: lev, USDPerPerf: math.Inf(1)}
		n := 0
		for i, cell := range cells {
			if cell.Perf < lev {
				continue
			}
			n += weights[i]
			if cell.Instance.OnDemandUSD > 0 {
				if cpp := cell.Instance.OnDemandUSD / cell.Perf; cpp < pt.USDPerPerf {
					pt.USDPerPerf = cpp
					pt.Instance = cell.Instance.ID
				}
			}
		}
		pt.Fleet = float64(n) / float64(c.Total)
		if math.IsInf(pt.USDPerPerf, 1) {
			pt.USDPerPerf = 0
		}
		fr.Curve = append(fr.Curve, pt)
	}
	for _, p := range c.Policies {
		if pick := p.Pick(cells); pick != nil {
			fr.Picks[p.Name()] = pick
		}
	}
	return fr
}

// Stats is the per-request fleet summary the relax command reports.
type Stats struct {
	Matched   int     `json:"matched"`      // instances with perf > 0
	Native    int     `json:"native"`       // verdict 0 on every ladder
	USDPerf   float64 `json:"usd_per_perf"` // cheapest $/perf-hr, 0 = none priced
	USDNative float64 `json:"usd_native"`   // cheapest native $/perf-hr, 0 = none
}

// GradeStats computes Stats the naive way, one instance at a time. The
// compiled Stats must agree with it exactly; tests hold them together.
func GradeStats(t *shapes.Template, instances []*graph.Instance,
	grader Grader) Stats {
	var s Stats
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

// Stats is the compiled, cached equivalent of GradeStats.
func (c *Compiled) Stats(t *shapes.Template) Stats {
	c.Requests++
	k := GradeKey(t)
	if s, ok := c.stats[k]; ok {
		return s
	}
	c.Keys++
	var s Stats
	for _, cl := range c.Classes {
		v := c.Grader.Grade(t, cl.Exemplar)
		p := v.Perf()
		if p <= 0 {
			continue
		}
		s.Matched += len(cl.Members)
		if v.Native() {
			s.Native += len(cl.Members)
		}
		if cl.Exemplar.OnDemandUSD > 0 {
			cpp := cl.Exemplar.OnDemandUSD / p
			if s.USDPerf == 0 || cpp < s.USDPerf {
				s.USDPerf = cpp
			}
			if v.Native() && (s.USDNative == 0 || cpp < s.USDNative) {
				s.USDNative = cpp
			}
		}
	}
	c.stats[k] = s
	return s
}
