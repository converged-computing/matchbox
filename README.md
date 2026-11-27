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

## The quotient

Every predicate above reads only a handful of fields from each side. Two
instances that agree on those fields — architecture, EFA, and the multiset
of core/memory/gpu children — are indistinguishable to every request and
can differ only in price; since every dispatch policy tie-breaks through
price, the cheapest member answers for all of them. Two requests that
agree on their floors and signature are indistinguishable to every
instance. So the match relation factors through quotient maps on both
sides, and matchbox computes it on the quotient: verdict-equivalence
classes of instances (`graph.Classes`) times demand keys of requests
(`score.GradeKey`), with answers fanned back out by bookkeeping.

Measured on the real workload (32,078 request templates x 1,847 instance
types): the fleet collapses to **546 classes**, the templates to **20,456
demand keys**, and work drops from O(templates x instances) to
O(keys x classes). The full priced-frontier job goes from 5.9 s to
**372 ms** (verified identical output, `-verify`), the relaxation sweep
from 5.6 s to **864 ms**, and a *never-seen* request gets its complete
priced frontier — grade 546 classes, build the curve, run three policies —
in about **60 µs single-threaded**. The quotient also absorbs fleet
growth: adding a region or zone duplicates instance types, which adds
class members, not classes, so dispatch latency stays flat as the graph
multiplies.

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
wrote 32078 relaxation rows to relax.jsonl in 864ms
```

`frontier` and `relax` run on the quotient and accept `-verify`, which
re-runs the naive per-instance path and requires exact agreement.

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
  Ships with `quotient` (production: class-compressed), `twostage`
  (per-instance prune + verify), and `exhaustive` (no-pruning baseline);
  adapters for other solvers or schedulers register here.
- `score.Grader` — produces the verdict vector for a cell. Ships with
  `DemandGrader` (what the jobscript asked for); a grader that joins
  container-image facts implements the same interface.
- `score.Policy` — a dispatch policy, registered in `score.Policies`
  (`min_cost`, `max_native`, `min_waste` built in).

`matchbox bench` races every registered matcher on the same workload and
fails loudly if any two disagree:

```console
$ matchbox bench -graph cloud-jgf.json -templates templates.jsonl -sample 0
  exhaustive       2.104s    28.2M pairs/s  matched 15939260
  quotient          455ms   130.1M pairs/s  matched 15939260
  twostage          996ms    59.5M pairs/s  matched 15939260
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
