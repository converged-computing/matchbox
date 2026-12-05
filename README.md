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

Measured on the real workload (35,160 request templates x 1,847 instance
types): the fleet collapses to **533 classes**, the templates to **22,743
demand keys**, and work drops from O(templates x instances) to
O(keys x classes). The full priced-frontier job goes from 6.4 s to
**410 ms** (verified identical output, `-verify`), the relaxation sweep
from 5.7 s to **970 ms**, and a *never-seen* request gets its complete
priced frontier — grade 533 classes, build the curve, run three policies —
in about **50 µs single-threaded** (`GOMAXPROCS=1`; about 75 µs each when 16
workers run at once). The quotient also absorbs fleet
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
pairs 64940520, matched 17393401, pruned 47547119 (73.2%), exact stage overturned 0
prune+verify wall time 1.13s (52.4M pairs/s)

$ matchbox frontier -graph cloud-jgf.json -templates templates.jsonl \
    -prices topology/prices -out frontiers.jsonl

$ matchbox relax -graph cloud-jgf.json -templates templates.jsonl \
    -prices topology/prices -out relax.jsonl
wrote 32078 relaxation rows to relax.jsonl in 864ms
```

`frontier` and `relax` run on the quotient and accept `-verify`, which
re-runs the naive per-instance path and requires exact agreement.
`matchbox export -out export.json` writes the instance set and template
floors/signatures in the wire form the baseline workers consume.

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
  (per-instance prune + verify), `exhaustive` (no-pruning baseline), and
  two external baselines (`duckdb`, `vf2` — see Baselines below);
  adapters for other solvers or schedulers register here.
- `score.Grader` — produces the verdict vector for a cell. Ships with
  `DemandGrader` (what the jobscript asked for); a grader that joins
  container-image facts implements the same interface.
- `score.Policy` — a dispatch policy, registered in `score.Policies`
  (`min_cost`, `max_native`, `min_waste` built in).

`matchbox bench` races the chosen matchers (`-matchers`, default the
three native ones) on the same workload and fails loudly if any two
disagree:

```console
$ matchbox bench -graph cloud-jgf.json -templates templates.jsonl -sample 0
  exhaustive       2.104s    28.2M pairs/s  matched 15939260
  quotient          455ms   130.1M pairs/s  matched 15939260
  twostage          996ms    59.5M pairs/s  matched 15939260
all matchers agree on every template
```

## Baselines

Two external engines implement the same match relation independently and
plug in as matchers (worker processes in `baselines/`, speaking JSONL;
`pip install duckdb igraph`). Racing them answers "fast compared to
what?" and cross-checks our matchers against code that shares nothing
with this repository.

- `duckdb` — the match relation as relational queries: one parameterized
  DuckDB query per request over instance and gpu-child tables.
- `vf2` — each (request, instance) pair encoded as labelled-star
  subgraph isomorphism, solved by igraph's VF2 (C implementation).

```console
$ matchbox bench ... -sample 0 -matchers quotient,duckdb
  quotient          358ms   165.6M pairs/s  matched 15939260
  duckdb        1m17.544s     0.8M pairs/s  matched 15939260
all matchers agree on every template

$ matchbox bench ... -sample 200 -matchers exhaustive,quotient,twostage,duckdb,vf2
  exhaustive         10ms    38.2M pairs/s  matched 91178
  quotient            4ms    97.0M pairs/s  matched 91178
  twostage            4ms    83.5M pairs/s  matched 91178
  duckdb            416ms     0.9M pairs/s  matched 91178
  vf2              1.882s     0.2M pairs/s  matched 91178
all matchers agree on every template
```

Per request, that is ~2.4 ms (DuckDB, matching only) and ~9.6 ms (VF2,
matching only) against the quotient engine's ~50 µs for a *complete
priced frontier*. Batch mode: `matchbox export` writes the match inputs,
and `baselines/duckdb_join.py` computes all 64.9M pairs as one SQL join —
3.5 s as naively phrased, 449 ms after the reasonable hand optimization
(precompute gpu-eligible sums per distinct vendor/floor combination,
which is the quotient idea rediscovered in SQL); both return exactly
17,393,401 pairs. Subgraph isomorphism needs more help: counts must
become unit vertices, and ordered constraints (capability floors, arch
wildcards, memory quantities) must be pre-resolved into labels because
iso has only label equality. Worse, VF2 cannot refuse a
one-core-short pair in reasonable time — refusal is factorial in the
pool size (34 s to refuse an 11-core request on a 10-core target;
`baselines/vf2_blowup.py` measures it) — so the `vf2` worker carries the
label-counting precheck that the Glasgow solver performs natively.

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
