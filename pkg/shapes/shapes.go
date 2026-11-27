// Package shapes reads request templates: canonicalized jobspec resource
// trees with constraint signatures, as produced by the jobscript-harvester
// shape extraction (one JSON object per line).
//
// A canonical tree is written type[count unit](child,child,...), with '*'
// for a count the script never pinned (an UNCONSTRAINED dimension: its fit
// floor is 1 and it may scale to fill the instance).
package shapes

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
)

// Signature is the part of a request the supply side can act on,
// beyond the tree itself.
type Signature struct {
	GPUVendor      string `json:"gpu_vendor"`
	GPUFloor       string `json:"gpu_floor"`
	GPUModelPinned bool   `json:"gpu_model_pinned"`
	Arch           string `json:"arch"`
	Fabric         string `json:"fabric"` // "required" or empty
	Exclusive      bool   `json:"exclusive"`
}

// Template is one deduplicated request shape with its demand weights.
type Template struct {
	ID        string         `json:"template_id"`
	Tree      string         `json:"tree"`
	NodeShape string         `json:"node_shape"`
	Multinode bool           `json:"multinode"`
	Sig       Signature      `json:"sig"`
	Scripts   int            `json:"scripts"`
	Repos     int            `json:"n_repos"`
	Managers  map[string]int `json:"managers"`

	nodes  []*Node // parsed NodeShape, cached by Floors
	floors *Floors // memoized footprint, cached by Floors
}

// Node is one vertex of a parsed canonical tree.
type Node struct {
	Type     string
	Count    int  // 1 when unconstrained
	Elastic  bool // true when the count was '*'
	Unit     string
	Children []*Node
}

// Load reads templates from a JSONL file.
func Load(path string) ([]*Template, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []*Template
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for sc.Scan() {
		t := &Template{}
		if err := json.Unmarshal(sc.Bytes(), t); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if t.nodes, err = Parse(t.NodeShape); err != nil {
			return nil, fmt.Errorf("%s %s: %w", path, t.ID, err)
		}
		out = append(out, t)
	}
	return out, sc.Err()
}

// Parse reads a canonical form back into a tree. The empty string is an
// empty (fully unconstrained) request.
func Parse(s string) ([]*Node, error) {
	p := &parser{s: s}
	if s == "" {
		return nil, nil
	}
	nodes := []*Node{}
	for {
		n, err := p.node()
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
		if !p.eat(',') {
			break
		}
	}
	if p.pos != len(p.s) {
		return nil, fmt.Errorf("trailing input at %d in %q", p.pos, s)
	}
	return nodes, nil
}

type parser struct {
	s   string
	pos int
}

func (p *parser) eat(c byte) bool {
	if p.pos < len(p.s) && p.s[p.pos] == c {
		p.pos++
		return true
	}
	return false
}

func (p *parser) node() (*Node, error) {
	start := p.pos
	for p.pos < len(p.s) && isWord(p.s[p.pos]) {
		p.pos++
	}
	if p.pos == start || !p.eat('[') {
		return nil, fmt.Errorf("expected type[ at %d in %q", start, p.s)
	}
	n := &Node{Type: p.s[start:p.pos-1], Count: 1}
	if p.eat('*') {
		n.Elastic = true
	} else {
		d := p.pos
		for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
			p.pos++
		}
		v, err := strconv.Atoi(p.s[d:p.pos])
		if err != nil {
			return nil, fmt.Errorf("bad count at %d in %q", d, p.s)
		}
		n.Count = v
	}
	u := p.pos
	for p.pos < len(p.s) && isWord(p.s[p.pos]) {
		p.pos++
	}
	n.Unit = p.s[u:p.pos]
	if !p.eat(']') {
		return nil, fmt.Errorf("expected ] at %d in %q", p.pos, p.s)
	}
	if p.eat('(') {
		for {
			c, err := p.node()
			if err != nil {
				return nil, err
			}
			n.Children = append(n.Children, c)
			if !p.eat(',') {
				break
			}
		}
		if !p.eat(')') {
			return nil, fmt.Errorf("expected ) at %d in %q", p.pos, p.s)
		}
	}
	return n, nil
}

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
		c >= '0' && c <= '9' || c == '_'
}

// Floors is a request's minimal per-node footprint: the smallest amount of
// each resource that satisfies it on one node. Elastic marks dimensions
// whose count was unconstrained (they can grow to fill the instance, so
// they contribute no waste).
type Floors struct {
	Cores, GPUs, MemoryMiB   int
	CoresElastic, MemElastic bool
}

// Floors computes the per-node footprint of the template's node shape.
// The result is memoized: the tree is immutable after parse, and the
// grader calls this once per (template, instance) pair.
func (t *Template) Floors() Floors {
	if t.floors != nil {
		return *t.floors
	}
	var f Floors
	if t.nodes == nil {
		t.nodes, _ = Parse(t.NodeShape)
	}
	var walk func(ns []*Node, mult int, elastic bool)
	walk = func(ns []*Node, mult int, elastic bool) {
		for _, n := range ns {
			e := elastic || n.Elastic
			switch n.Type {
			case "core":
				f.Cores += n.Count * mult
				f.CoresElastic = f.CoresElastic || e
			case "gpu":
				f.GPUs += n.Count * mult
			case "memory":
				f.MemoryMiB += n.Count * mult
				f.MemElastic = f.MemElastic || e
			}
			walk(n.Children, mult*n.Count, e)
		}
	}
	walk(t.nodes, 1, false)
	t.floors = &f
	return f
}
