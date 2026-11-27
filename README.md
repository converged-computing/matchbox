# matchbox

Match job requests against a composed cloud resource graph, and score
every match as a priced performance frontier — never a yes/no.

A box of precomputed matches: requests come from
[jobscript-harvester](https://github.com/converged-computing/jobscript-harvester)
shape extraction (canonical Flux jobspec trees, RFC 14), the supply graph
and price snapshots come from
[cloud-topology](https://github.com/converged-computing/cloud-topology)
(one JSON Graph Format graph spanning clouds). matchbox sits in front of
traversal-time scheduling (Fluxion): it compiles the ecosystem-scale part
of the matching problem into lookups, and leaves placement within a
cluster to the scheduler.

## How it matches

1. **Prune.** Each request decomposes into local per-resource predicates
   (enough cores, enough memory, enough GPUs at a compute-capability
   floor, fabric present, architecture), checked over flat columns of all
   instances at once. Most candidates die here.
2. **Verify.** Survivors get an exact embedding of the request's per-node
   tree into the instance's containment subtree. Slots are virtual bundles
   (Flux semantics) packed into physical pools with integer
   multiplicities. The two stages must agree wherever both claim a
   verdict; disagreement counts are reported, not hidden.

## How it scores

Each surviving cell is a verdict vector, one ordered ladder per dimension
(GPU: native / upgraded / fail; cores: fit / SMT-oversubscribed / fail;
fabric: EFA / TCP / fail; ...), with waste ratios recorded. Degraded rungs
carry mechanism-derived throughput multipliers (estimates until measured).
The collapse happens last: a request's result is a curve — the fraction of
the fleet available at each minimum performance level, priced — and a
dispatch policy (min cost, max native, min waste) is a point on the curve.

## Use

```console
$ go build ./cmd/matchbox

$ matchbox match -graph cloud-jgf.json -templates templates.jsonl
pairs 59248066: pruned 43308806 (73.1%), matched 15939260, exact stage overturned 0
prune+verify wall time 1.13s (52.4M pairs/s)

$ matchbox frontier -graph cloud-jgf.json -templates templates.jsonl \
    -prices topology/prices -out frontiers.jsonl

$ matchbox relax -graph cloud-jgf.json -templates templates.jsonl \
    -prices topology/prices -out relax.jsonl
wrote 32078 relaxation rows to relax.jsonl in 5.6s
```

`relax` measures the cost of specificity: for every request it drops each
constraint (exact GPU model, GPU vendor, fabric requirement, CPU
architecture) one at a time — and all together — and records what the
fleet gives back: matched instances, native options, and the cheapest
dollars per performance-hour. The tree is never relaxed, only the
signature: loosening changes WHAT was asked for, never HOW MUCH.

Inputs:

| Input | Producer |
|---|---|
| `cloud-jgf.json` | cloud-topology `topology/expand.py` |
| `templates.jsonl` | jobscript-harvester shapes, canonicalized (one JSON object per template: tree, per-node shape, constraint signature, demand weights) |
| price snapshots | cloud-topology `aws/cmd/prices`, `google/cmd/prices` |

## Extending it

Three interfaces are the extension points for new experiments:

- `match.Matcher` — a matching algorithm, registered in `match.Builders`.
  Ships with `twostage` (production) and `exhaustive` (no-pruning
  baseline); adapters for other solvers or schedulers register here.
- `score.Grader` — produces the verdict vector for a cell. Ships with
  `DemandGrader` (what the jobscript asked for); a grader that joins
  container-image facts implements the same interface.
- `score.Policy` — a dispatch policy, registered in `score.Policies`
  (`min_cost`, `max_native`, `min_waste` built in).

`matchbox bench` races every registered matcher on the same workload and
fails loudly if any two disagree:

```console
$ matchbox bench -graph cloud-jgf.json -templates templates.jsonl -sample 0
  exhaustive       2.312s    25.6M pairs/s  matched 15939260
  twostage         1.021s    58.0M pairs/s  matched 15939260
all matchers agree on every template
```

## Packages

- `pkg/caps` — accelerator name → compute capability, one table for both
  sides of the match; capability floors over alternative tokens.
- `pkg/shapes` — canonical request trees: parser, per-node footprints,
  unconstrained (`*`) dimensions are elastic, never guessed.
- `pkg/graph` — the composed JGF graph and price snapshots.
- `pkg/match` — Matcher implementations (prune+verify, exhaustive).
- `pkg/score` — Graders, verdict ladders, Policies, frontier collapse.

```console
$ go test ./...
```
