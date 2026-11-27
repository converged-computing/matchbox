package graph

import "testing"

func inst(id, arch string, cores, tpc, memMB int, gpuCap string,
	gpus int, efa bool, usd float64) *Instance {
	i := &Instance{ID: id, Arch: arch, GPUVendors: map[string]bool{},
		OnDemandUSD: usd,
		Children: []Resource{
			{Type: "core", Size: cores, ThreadsPerCore: tpc},
			{Type: "memory", Size: memMB},
		}}
	if gpus > 0 {
		i.Children = append(i.Children, Resource{Type: "gpu", Size: gpus,
			Vendor: "nvidia", Capability: gpuCap})
	}
	if efa {
		i.Children = append(i.Children, Resource{Type: "nic", EFA: true})
		i.EFA = true
	}
	return i
}

func TestClassesPartition(t *testing.T) {
	fleet := []*Instance{
		inst("a", "amd64", 8, 2, 32768, "", 0, false, 0.30),
		inst("b", "amd64", 8, 2, 32768, "", 0, false, 0.20), // same class as a
		inst("c", "arm64", 8, 2, 32768, "", 0, false, 0.20), // arch splits
		inst("d", "amd64", 8, 2, 32768, "", 0, true, 0.20),  // efa splits
		inst("e", "amd64", 8, 2, 32768, "8.0", 4, false, 5), // gpu splits
		inst("f", "amd64", 8, 1, 32768, "", 0, false, 0.20), // tpc splits
	}
	classes := Classes(fleet)
	if len(classes) != 5 {
		t.Fatalf("expected 5 classes, got %d", len(classes))
	}
	seen := map[int]bool{}
	for _, c := range classes {
		for _, m := range c.Members {
			if seen[m] {
				t.Fatalf("instance %d in two classes", m)
			}
			seen[m] = true
		}
	}
	if len(seen) != len(fleet) {
		t.Fatalf("classes cover %d of %d instances", len(seen), len(fleet))
	}
	// exemplar of the {a,b} class must be the cheaper b
	if classes[0].Exemplar.ID != "b" || classes[0].ExemplarIdx != 1 {
		t.Fatalf("exemplar should be the cheapest member: %+v", classes[0])
	}
	if got := ClassOf(fleet, classes); got[0] != got[1] || got[0] == got[2] {
		t.Fatalf("ClassOf wrong: %v", got)
	}
}
