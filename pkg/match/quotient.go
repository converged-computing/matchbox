package match

import (
	"fmt"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

func init() {
	Builders["quotient"] = func(in []*graph.Instance) (Matcher, error) {
		return NewQuotient(in), nil
	}
}

// Quotient computes the match relation on its quotient: instances
// collapse to verdict-equivalence classes (graph.Classes), templates
// collapse to embed keys (the only parts of a template Embed reads),
// each unique (key x class) cell is decided once by exact embedding of
// the class exemplar, and the answer fans out to class members. Same
// relation, exponentially less work; Agreement holds against the
// per-instance matchers by construction and is checked anyway.
type Quotient struct {
	Instances []*graph.Instance
	classes   []graph.Class
	classOf   []int
	cache     map[string][]bool // embed key -> per-class verdict

	ClassEvals int // exact embeddings actually run
	Hits       int // Match calls answered from cache
}

// NewQuotient builds the quotient matcher.
func NewQuotient(instances []*graph.Instance) *Quotient {
	classes := graph.Classes(instances)
	return &Quotient{
		Instances: instances,
		classes:   classes,
		classOf:   graph.ClassOf(instances, classes),
		cache:     map[string][]bool{},
	}
}

// Name implements Matcher.
func (m *Quotient) Name() string { return "quotient" }

// embedKey covers exactly what Embed reads of a template: the floors
// and the signature fields that select pool members.
func embedKey(t *shapes.Template) string {
	f := t.Floors()
	return fmt.Sprintf("%d|%d|%d|%s|%s|%s|%s", f.Cores, f.GPUs, f.MemoryMiB,
		t.Sig.GPUVendor, t.Sig.GPUFloor, t.Sig.Arch, t.Sig.Fabric)
}

// Match implements Matcher.
func (m *Quotient) Match(t *shapes.Template) []int {
	k := embedKey(t)
	ok, hit := m.cache[k]
	if hit {
		m.Hits++
	} else {
		ok = make([]bool, len(m.classes))
		for ci, cl := range m.classes {
			ok[ci], _ = Embed(t, cl.Exemplar)
			m.ClassEvals++
		}
		m.cache[k] = ok
	}
	var out []int
	for i := range m.Instances {
		if ok[m.classOf[i]] {
			out = append(out, i)
		}
	}
	return out
}
