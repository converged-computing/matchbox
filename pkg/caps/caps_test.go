package caps

import "testing"

func TestCapability(t *testing.T) {
	cases := []struct{ in, vendor, cap string }{
		{"a100", "nvidia", "8.0"},
		{"NVIDIA_H100_80GB_HBM3", "nvidia", "9.0"},
		{"rtx_4090", "nvidia", "8.9"},
		{"MI250", "amd", "gfx90a"},
		{"tesla", "nvidia", ""},
		{"cpuonly", "", ""},
	}
	for _, c := range cases {
		v, cp := Capability(c.in)
		if v != c.vendor || cp != c.cap {
			t.Errorf("Capability(%q) = %q,%q want %q,%q",
				c.in, v, cp, c.vendor, c.cap)
		}
	}
}

func TestFloorAlternatives(t *testing.T) {
	// alternatives: satisfied by the weakest named
	vendor, floor, named := Floor("gpu-v100|gpu-l40s", "")
	if vendor != "nvidia" || floor != "7.0" || len(named) != 2 {
		t.Fatalf("got %q %q %v", vendor, floor, named)
	}
}

func TestAtLeast(t *testing.T) {
	if !AtLeast("9.0", "8.6") {
		t.Error("9.0 should satisfy floor 8.6")
	}
	if AtLeast("8.0", "8.6") {
		t.Error("8.0 must not satisfy floor 8.6")
	}
	// AMD code objects are per-arch: exact match only
	if AtLeast("gfx942", "gfx90a") {
		t.Error("gfx archs must match exactly")
	}
	if !AtLeast("gfx90a", "gfx90a") {
		t.Error("gfx90a satisfies itself")
	}
	// never cross vendors
	if AtLeast("9.0", "gfx90a") || AtLeast("gfx942", "8.0") {
		t.Error("sm and gfx must not satisfy each other")
	}
}
