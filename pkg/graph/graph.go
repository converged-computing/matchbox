// Package graph loads the composed cloud resource graph (JSON Graph
// Format, as written by cloud-topology's topology/expand.py: one graph,
// both clouds, cluster0 -> cloud -> instance type -> resources) and the
// price snapshots that attach to its instance vertices.
package graph

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Resource is one child vertex of an instance (core, memory, gpu, nic).
type Resource struct {
	Type           string `json:"type"`
	Size           int    `json:"size"`
	Unit           string `json:"unit"`
	ThreadsPerCore int    `json:"threads_per_core"`
	Vendor         string `json:"vendor"`
	Model          string `json:"model"`
	Capability     string `json:"capability"`
	MemoryMiB      int    `json:"memory_mib"`
	Gbps           float64 `json:"gbps"`
	EFA            bool   `json:"efa"`
}

// Instance is one instance-type vertex with its containment subtree.
type Instance struct {
	ID       string // "aws/c5a.12xlarge"
	Cloud    string
	Name     string
	Arch     string
	Children []Resource

	// derived, filled by Load for the pruning columns
	Cores, Threads, MemoryMB, GPUs int
	GPUCaps                        []string
	GPUVendors                     map[string]bool
	EFA                            bool

	OnDemandUSD float64 // hourly; 0 = unpriced
	SpotUSD     float64 // best across zones; 0 = unpriced
}

type jgfMeta struct {
	Type           string  `json:"type"`
	Name           string  `json:"name"`
	Cloud          string  `json:"cloud"`
	Arch           string  `json:"arch"`
	Size           int     `json:"size"`
	Unit           string  `json:"unit"`
	ThreadsPerCore int     `json:"threads_per_core"`
	Vendor         string  `json:"vendor"`
	Model          string  `json:"model"`
	Capability     string  `json:"capability"`
	MemoryMiB      int     `json:"memory_mib"`
	Gbps           float64 `json:"gbps"`
	EFA            bool    `json:"efa"`
}

type jgf struct {
	Graph struct {
		Nodes []struct {
			ID       string  `json:"id"`
			Metadata jgfMeta `json:"metadata"`
		} `json:"nodes"`
		Edges []struct {
			Source string `json:"source"`
			Target string `json:"target"`
		} `json:"edges"`
	} `json:"graph"`
}

// Load reads the composed JGF graph into instance subtrees.
func Load(path string) ([]*Instance, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var g jgf
	if err := json.Unmarshal(raw, &g); err != nil {
		return nil, err
	}
	meta := map[string]jgfMeta{}
	for _, n := range g.Graph.Nodes {
		meta[n.ID] = n.Metadata
	}
	byID := map[string]*Instance{}
	var out []*Instance
	for _, n := range g.Graph.Nodes {
		if n.Metadata.Type == "node" { // instance-type vertices
			inst := &Instance{
				ID: n.ID, Cloud: n.Metadata.Cloud,
				Name: n.Metadata.Name, Arch: n.Metadata.Arch,
				GPUVendors: map[string]bool{},
			}
			byID[n.ID] = inst
			out = append(out, inst)
		}
	}
	for _, e := range g.Graph.Edges {
		inst, ok := byID[e.Source]
		if !ok {
			continue
		}
		m := meta[e.Target]
		r := Resource{Type: m.Type, Size: m.Size, Unit: m.Unit,
			ThreadsPerCore: m.ThreadsPerCore, Vendor: m.Vendor,
			Model: m.Model, Capability: m.Capability,
			MemoryMiB: m.MemoryMiB, Gbps: m.Gbps, EFA: m.EFA}
		inst.Children = append(inst.Children, r)
		switch r.Type {
		case "core":
			inst.Cores += r.Size
			tpc := r.ThreadsPerCore
			if tpc == 0 {
				tpc = 1
			}
			inst.Threads += r.Size * tpc
		case "memory":
			inst.MemoryMB += r.Size
		case "gpu":
			inst.GPUs += r.Size
			if r.Capability != "" {
				inst.GPUCaps = append(inst.GPUCaps, r.Capability)
			}
			if r.Vendor != "" {
				inst.GPUVendors[r.Vendor] = true
			}
		case "nic":
			inst.EFA = inst.EFA || r.EFA
		}
	}
	return out, nil
}

type priceFile struct {
	Region   string                        `json:"region"`
	OnDemand map[string]float64            `json:"on_demand"`
	Spot     map[string]map[string]float64 `json:"spot"`
}

// LoadPrices attaches every price snapshot in dir (aws-*.json, gcp-*.json)
// to the instances. Returns how many instances got an on-demand price.
func LoadPrices(dir string, instances []*Instance) (int, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return 0, err
	}
	od := map[string]float64{}
	spot := map[string]float64{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return 0, err
		}
		var p priceFile
		if err := json.Unmarshal(raw, &p); err != nil {
			return 0, err
		}
		cloud := "gcp"
		if strings.Contains(filepath.Base(f), "aws") {
			cloud = "aws"
		}
		for name, v := range p.OnDemand {
			od[cloud+"/"+name] = v
		}
		for name, zones := range p.Spot {
			best := 0.0
			for _, v := range zones {
				if v > 0 && (best == 0 || v < best) {
					best = v
				}
			}
			if best > 0 {
				spot[cloud+"/"+name] = best
			}
		}
	}
	n := 0
	for _, inst := range instances {
		if v, ok := od[inst.ID]; ok {
			inst.OnDemandUSD = v
			n++
		}
		if v, ok := spot[inst.ID]; ok {
			inst.SpotUSD = v
		}
	}
	return n, nil
}
