package match

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/converged-computing/matchbox/pkg/graph"
	"github.com/converged-computing/matchbox/pkg/shapes"
)

// External baseline matchers. Each is a worker process (see baselines/)
// holding an independent implementation of the match relation: the Go
// side sends the instance set once, then one request per Match call, and
// requires the exact answer set back. Racing them in `matchbox bench`
// therefore both times the baseline and cross-checks our own matchers
// against implementations that share none of this code.
//
//   - duckdb: the match relation as relational queries over instance and
//     gpu-child tables (one parameterized query per request).
//   - vf2:    each (request, instance) pair as labelled-star subgraph
//     isomorphism solved by igraph's VF2, with the counting precheck VF2
//     needs to terminate on infeasible pairs (see baselines/vf2_worker.py).
func init() {
	for _, name := range []string{"duckdb", "vf2"} {
		name := name
		Builders[name] = func(in []*graph.Instance) (Matcher, error) {
			m, err := NewExtern(name, workerPath(name), in)
			if err != nil {
				return nil, fmt.Errorf("%s worker: %w (pip install duckdb "+
					"igraph; or set MATCHBOX_BASELINES to the baselines/ "+
					"dir)", name, err)
			}
			return m, nil
		}
	}
}

func workerPath(name string) string {
	dir := os.Getenv("MATCHBOX_BASELINES")
	if dir == "" {
		dir = "baselines"
	}
	return filepath.Join(dir, name+"_worker.py")
}

// InstancePayload is what a worker needs to know about one instance:
// the derived pool columns plus the gpu children (whose eligibility
// depends on each request's vendor and capability floor).
type InstancePayload struct {
	ID      string       `json:"id"`
	Arch    string       `json:"arch"`
	EFA     bool         `json:"efa"`
	Threads int          `json:"threads"`
	MemMB   int          `json:"mem_mb"`
	GPUs    []GPUPayload `json:"gpus"`
}

// GPUPayload is one gpu child of an instance.
type GPUPayload struct {
	Vendor string `json:"vendor"`
	Cap    string `json:"cap"`
	Size   int    `json:"size"`
}

// RequestPayload is the part of a template the match relation reads:
// per-node floors plus the constraint signature.
type RequestPayload struct {
	ID     string `json:"id,omitempty"`
	Cores  int    `json:"cores"`
	GPUs   int    `json:"gpus"`
	MemMiB int    `json:"mem_mib"`
	Arch   string `json:"arch"`
	Fabric string `json:"fabric"`
	Vendor string `json:"vendor"`
	Floor  string `json:"floor"`
}

// Payloads converts loaded instances and templates to the worker wire
// form (also used by `matchbox export`).
func Payloads(instances []*graph.Instance,
	templates []*shapes.Template) ([]InstancePayload, []RequestPayload) {
	ip := make([]InstancePayload, len(instances))
	for i, inst := range instances {
		p := InstancePayload{ID: inst.ID, Arch: inst.Arch, EFA: inst.EFA,
			Threads: inst.Threads, MemMB: inst.MemoryMB,
			GPUs: []GPUPayload{}}
		for _, r := range inst.Children {
			if r.Type == "gpu" {
				p.GPUs = append(p.GPUs,
					GPUPayload{r.Vendor, r.Capability, r.Size})
			}
		}
		ip[i] = p
	}
	rp := make([]RequestPayload, len(templates))
	for i, t := range templates {
		rp[i] = requestPayload(t)
		rp[i].ID = t.ID
	}
	return ip, rp
}

func requestPayload(t *shapes.Template) RequestPayload {
	f := t.Floors()
	return RequestPayload{
		Cores: f.Cores, GPUs: f.GPUs, MemMiB: f.MemoryMiB,
		Arch: t.Sig.Arch, Fabric: t.Sig.Fabric,
		Vendor: t.Sig.GPUVendor, Floor: t.Sig.GPUFloor,
	}
}

// Extern runs one baseline worker process and speaks JSONL to it.
type Extern struct {
	name string
	cmd  *exec.Cmd
	in   io.Writer
	out  *bufio.Scanner
	enc  *json.Encoder
}

// NewExtern starts the worker, sends it the instance set, and waits for
// its ready line. Table/graph build time is paid here, symmetric with
// the Go matchers that precompute in their constructors.
func NewExtern(name, script string,
	instances []*graph.Instance) (*Extern, error) {
	if _, err := os.Stat(script); err != nil {
		return nil, err
	}
	cmd := exec.Command("python3", script)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	m := &Extern{name: name, cmd: cmd, in: stdin, out: sc,
		enc: json.NewEncoder(stdin)}

	ip, _ := Payloads(instances, nil)
	if err := m.enc.Encode(map[string]any{"instances": ip}); err != nil {
		return nil, err
	}
	var ready struct {
		OK  bool   `json:"ok"`
		Err string `json:"err"`
	}
	if err := m.read(&ready); err != nil {
		return nil, err
	}
	if !ready.OK {
		return nil, fmt.Errorf("worker not ready: %s", ready.Err)
	}
	return m, nil
}

func (m *Extern) read(v any) error {
	if !m.out.Scan() {
		if err := m.out.Err(); err != nil {
			return err
		}
		return fmt.Errorf("%s worker exited", m.name)
	}
	return json.Unmarshal(m.out.Bytes(), v)
}

// Name implements Matcher.
func (m *Extern) Name() string { return m.name }

// Match implements Matcher: one round trip to the worker.
func (m *Extern) Match(t *shapes.Template) []int {
	if err := m.enc.Encode(requestPayload(t)); err != nil {
		log.Fatalf("%s worker: %v", m.name, err)
	}
	var reply struct {
		Matched []int  `json:"matched"`
		Err     string `json:"err"`
	}
	if err := m.read(&reply); err != nil {
		log.Fatalf("%s worker: %v", m.name, err)
	}
	if reply.Err != "" {
		log.Fatalf("%s worker: %s", m.name, reply.Err)
	}
	return reply.Matched
}
