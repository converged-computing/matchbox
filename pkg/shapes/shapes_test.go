package shapes

import "testing"

func TestParseRoundTrip(t *testing.T) {
	for _, s := range []string{
		"slot[4](core[8],gpu[1],memory[65536MiB])",
		"slot[*](core[*])",
		"core[16]",
		"slot[2](core[4]),slot[1](gpu[2])",
	} {
		if _, err := Parse(s); err != nil {
			t.Errorf("Parse(%q): %v", s, err)
		}
	}
	for _, s := range []string{"slot[", "slot[x]", "slot[1](", "slot[1]x"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q): expected error", s)
		}
	}
}

func TestFloors(t *testing.T) {
	tpl := &Template{NodeShape: "slot[4](core[8],gpu[1],memory[65536MiB])"}
	f := tpl.Floors()
	if f.Cores != 32 || f.GPUs != 4 || f.MemoryMiB != 4*65536 {
		t.Fatalf("got %+v", f)
	}
	if f.CoresElastic || f.MemElastic {
		t.Fatalf("nothing elastic here: %+v", f)
	}

	tpl = &Template{NodeShape: "slot[*](core[*],gpu[1])"}
	f = tpl.Floors()
	if f.Cores != 1 || f.GPUs != 1 || !f.CoresElastic {
		t.Fatalf("unconstrained floor should be 1 and elastic: %+v", f)
	}
}
