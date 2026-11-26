// Package caps normalizes accelerator names to compute capabilities.
//
// One table serves both sides of a match: cloud catalog accelerator
// records (supply) and jobscript gpu_types/constraint tokens (demand).
// Unknown models map to empty values, never a guess.
package caps

import (
	"regexp"
	"strconv"
	"strings"
)

type entry struct {
	frag string
	cap  string
}

// nvidiaSM maps a lowercase name fragment to an NVIDIA SASS capability.
// Checked in order: more specific fragments first.
var nvidiaSM = []entry{
	{"gb300", "10.3"}, {"b300", "10.3"}, {"gb200", "10.0"}, {"b200", "10.0"},
	{"rtx pro 6000", "12.0"}, {"rtx pro", "12.0"},
	{"h200", "9.0"}, {"gh200", "9.0"}, {"h100", "9.0"},
	{"l40s", "8.9"}, {"l40", "8.9"}, {"l4", "8.9"},
	{"rtx 4090", "8.9"}, {"rtx4090", "8.9"}, {"ada", "8.9"},
	// a100 before a10/a10g: substring matching needs most-specific first
	{"a100", "8.0"}, {"a30", "8.0"},
	{"a10g", "8.6"}, {"a10", "8.6"}, {"a40", "8.6"},
	{"a6000", "8.6"}, {"a5000", "8.6"}, {"a4000", "8.6"},
	{"rtx 3090", "8.6"}, {"rtx3090", "8.6"},
	{"ampere", "8.0"},
	{"t4g", "7.5"}, {"t4", "7.5"},
	{"rtx8000", "7.5"}, {"rtx 8000", "7.5"}, {"quadro rtx", "7.5"},
	{"rtx2080", "7.5"}, {"rtx 2080", "7.5"}, {"turing", "7.5"},
	{"titan v", "7.0"}, {"v100", "7.0"}, {"volta", "7.0"},
	{"p100", "6.0"}, {"p40", "6.1"}, {"p4", "6.1"}, {"pascal", "6.0"},
	{"m60", "5.2"}, {"maxwell", "5.2"},
	{"k80", "3.7"}, {"k40", "3.5"}, {"k20", "3.5"}, {"kepler", "3.5"},
}

// amdGFX maps a lowercase name fragment to an AMD gfx architecture.
var amdGFX = []entry{
	{"mi300", "gfx942"}, {"mi250", "gfx90a"}, {"mi210", "gfx90a"},
	{"mi100", "gfx908"}, {"mi60", "gfx906"}, {"mi50", "gfx906"},
	{"radeon pro v520", "gfx1011"},
}

var sep = regexp.MustCompile(`[|,&+]`)

// Capability returns (vendor, capability) for one accelerator name token.
// capability is an sm string ("8.0") for NVIDIA or a gfx string
// ("gfx90a") for AMD; either may be empty when unknown.
func Capability(token string) (vendor, capability string) {
	t := strings.ToLower(token)
	t = strings.NewReplacer("_", " ", "-", " ").Replace(t)
	for _, e := range nvidiaSM {
		if strings.Contains(t, e.frag) {
			return "nvidia", e.cap
		}
	}
	for _, e := range amdGFX {
		if strings.Contains(t, strings.ReplaceAll(e.frag, "-", " ")) {
			return "amd", e.cap
		}
	}
	for _, w := range []string{"nvidia", "tesla", "geforce", "quadro", "cuda"} {
		if strings.Contains(t, w) {
			return "nvidia", ""
		}
	}
	for _, w := range []string{"amd", "radeon", "instinct"} {
		if strings.Contains(t, w) {
			return "amd", ""
		}
	}
	return "", ""
}

// Floor returns the weakest acceptable capability over '|'-alternative
// tokens in the given fields: a request satisfied by any alternative is
// satisfied by the weakest. Also returns the single vendor named ("mixed"
// if several) and every distinct capability recognized.
func Floor(fields ...string) (vendor, floor string, named []string) {
	vendors := map[string]bool{}
	caps := map[string]bool{}
	for _, f := range fields {
		for _, token := range sep.Split(f, -1) {
			token = strings.TrimSpace(token)
			if token == "" {
				continue
			}
			v, c := Capability(token)
			if v != "" {
				vendors[v] = true
			}
			if c != "" {
				caps[c] = true
			}
		}
	}
	for v := range vendors {
		if vendor == "" {
			vendor = v
		} else if vendor != v {
			vendor = "mixed"
		}
	}
	for c := range caps {
		named = append(named, c)
		if floor == "" || Less(c, floor) {
			floor = c
		}
	}
	return vendor, floor, named
}

// Less orders capabilities: gfx strings sort below sm numbers (an AMD pin
// never floors an NVIDIA one), sm numbers compare numerically.
func Less(a, b string) bool {
	ag, bg := strings.HasPrefix(a, "gfx"), strings.HasPrefix(b, "gfx")
	if ag != bg {
		return ag
	}
	if ag {
		return a < b
	}
	av, _ := strconv.ParseFloat(a, 64)
	bv, _ := strconv.ParseFloat(b, 64)
	return av < bv
}

// AtLeast reports whether capability have satisfies a floor of want.
// gfx architectures must match exactly (AMD code objects are per-arch);
// sm capabilities satisfy any lower floor.
func AtLeast(have, want string) bool {
	hg, wg := strings.HasPrefix(have, "gfx"), strings.HasPrefix(want, "gfx")
	if hg || wg {
		return have == want
	}
	hv, err1 := strconv.ParseFloat(have, 64)
	wv, err2 := strconv.ParseFloat(want, 64)
	return err1 == nil && err2 == nil && hv >= wv
}
