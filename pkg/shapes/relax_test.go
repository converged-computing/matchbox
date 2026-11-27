package shapes

import "testing"

func TestRelaxDropsOneConstraint(t *testing.T) {
	tpl := &Template{
		NodeShape: "slot[1](core[8],gpu[1])",
		Sig: Signature{GPUVendor: "nvidia", GPUFloor: "8.6",
			GPUModelPinned: true, Arch: "amd64", Fabric: "required"},
	}
	r := tpl.Relax("gpu_model")
	if r == nil || r.Sig.GPUModelPinned || r.Sig.GPUFloor != "" {
		t.Fatalf("gpu_model relax: %+v", r)
	}
	if r.Sig.GPUVendor != "nvidia" || r.Sig.Arch != "amd64" {
		t.Fatal("gpu_model relax must not touch other constraints")
	}
	if tpl.Sig.GPUFloor != "8.6" {
		t.Fatal("relax must not mutate the original")
	}

	if r = tpl.Relax("gpu_vendor"); r == nil || r.Sig.GPUVendor != "" ||
		r.Sig.GPUFloor != "" {
		t.Fatalf("gpu_vendor relax: %+v", r)
	}
	if r = tpl.Relax("fabric"); r == nil || r.Sig.Fabric != "" {
		t.Fatalf("fabric relax: %+v", r)
	}
	if r = tpl.Relax("arch"); r == nil || r.Sig.Arch != "" {
		t.Fatalf("arch relax: %+v", r)
	}
}

func TestRelaxAbsentConstraintIsNil(t *testing.T) {
	plain := &Template{NodeShape: "slot[*](core[*])"}
	for _, dim := range append(Relaxations, "bogus") {
		if r := plain.Relax(dim); r != nil {
			t.Errorf("relax %q on unconstrained template: want nil, got %+v",
				dim, r)
		}
	}
}

func TestRelaxCumulative(t *testing.T) {
	tpl := &Template{
		NodeShape: "slot[1](gpu[1])",
		Sig:       Signature{GPUVendor: "amd", GPUFloor: "gfx942", Fabric: "required"},
	}
	c := tpl
	for _, dim := range Relaxations {
		if r := c.Relax(dim); r != nil {
			c = r
		}
	}
	if c.Sig != (Signature{}) {
		t.Fatalf("after all relaxations the signature should be empty: %+v",
			c.Sig)
	}
	if c.NodeShape != tpl.NodeShape {
		t.Fatal("the tree must never be relaxed")
	}
}
