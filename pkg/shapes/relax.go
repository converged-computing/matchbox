package shapes

// Relaxations lists the constraints Relax can drop, in the order a
// requester would plausibly loosen them: the exact GPU model first,
// then the GPU vendor, then the fabric requirement, then the CPU
// architecture pin.
var Relaxations = []string{"gpu_model", "gpu_vendor", "fabric", "arch"}

// Relax returns a copy of the template with one named constraint
// dropped. The tree (slots, counts) is never touched: relaxing loosens
// WHAT was asked for, never HOW MUCH. It returns nil when the template
// does not carry that constraint, or for an unknown name, so callers
// can tell "nothing to drop" apart from "dropped".
func (t *Template) Relax(dim string) *Template {
	c := *t
	switch dim {
	case "gpu_model":
		if !t.Sig.GPUModelPinned && t.Sig.GPUFloor == "" {
			return nil
		}
		c.Sig.GPUModelPinned = false
		c.Sig.GPUFloor = ""
	case "gpu_vendor":
		if t.Sig.GPUVendor == "" {
			return nil
		}
		c.Sig.GPUVendor = ""
		c.Sig.GPUFloor = ""
		c.Sig.GPUModelPinned = false
	case "fabric":
		if t.Sig.Fabric == "" {
			return nil
		}
		c.Sig.Fabric = ""
	case "arch":
		if t.Sig.Arch == "" {
			return nil
		}
		c.Sig.Arch = ""
	default:
		return nil
	}
	return &c
}
