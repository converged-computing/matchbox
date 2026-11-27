#!/usr/bin/env python3
"""Each (request, instance) pair as subgraph isomorphism: a VF2 baseline.

Speaks the matchbox extern protocol (JSONL on stdin/stdout). Encoding:
both sides become labelled stars. The target is the instance — a root
vertex plus one vertex per hardware thread and one per gpu unit. The
pattern is the request — a root plus one vertex per core of its floor
and one per gpu. VF2 (igraph's C implementation) then decides whether
the pattern embeds injectively with matching labels.

What subgraph isomorphism cannot express natively, the encoder resolves
into labels, because iso has only label *equality*:
  - arch wildcards, the fabric requirement, and the memory floor (MiB
    quantities are not unit-decomposable) fold into the root label;
  - gpu vendor and capability-floor (an ordered >=) eligibility folds
    into each gpu unit's label, per request.

VF2 also needs a counting precheck to terminate: on a pair whose only
defect is a cardinality shortfall (request wants more cores than the
instance has), VF2 backtracks over all orderings of interchangeable
vertices — factorial time (baselines/vf2_blowup.py measures it). The
precheck compares label counts, which is what the Glasgow solver does
natively in preprocessing. The solver is still invoked on every pair it
can decide in reasonable time: all feasible pairs (it must confirm) and
all root-label mismatches (it refuses at depth zero).
"""
import json
import sys

import igraph as ig

ROOT_OK, CORE, GPU_OK, GPU_NO, ROOT_NO = 0, 1, 2, 3, 9


def at_least(have, want):
    """Port of caps.AtLeast: gfx exact, sm numeric >=."""
    if have.startswith("gfx") or want.startswith("gfx"):
        return have == want
    try:
        return float(have) >= float(want)
    except ValueError:
        return False


class Target:
    """One instance, prebuilt as a star graph with static structure.

    Only vertex colors change per request, and igraph takes colors as a
    per-call argument, so the graph itself is built once.
    """

    def __init__(self, inst):
        self.arch = inst["arch"]
        self.efa = inst["efa"]
        self.threads = inst["threads"]
        self.mem_mb = inst["mem_mb"]
        self.gpus = inst["gpus"]  # [{vendor, cap, size}]
        n = 1 + self.threads + sum(g["size"] for g in self.gpus)
        self.graph = ig.Graph(n, [(0, v) for v in range(1, n)])
        self.core_colors = [CORE] * self.threads

    def colors(self, r, root_ok, eligible):
        """Per-request color vector; eligible is a per-gpu-child bool list."""
        gpu_colors = []
        for ok, g in zip(eligible, self.gpus):
            gpu_colors.extend([GPU_OK if ok else GPU_NO] * g["size"])
        return [ROOT_OK if root_ok else ROOT_NO] + self.core_colors + gpu_colors


def pattern(r):
    n = 1 + r["cores"] + r["gpus"]
    g = ig.Graph(n, [(0, v) for v in range(1, n)])
    colors = [ROOT_OK] + [CORE] * r["cores"] + [GPU_OK] * r["gpus"]
    return g, colors


def main():
    out = sys.stdout
    init = json.loads(sys.stdin.readline())
    targets = [Target(i) for i in init["instances"]]
    print(json.dumps({"ok": True}), file=out, flush=True)

    for line in sys.stdin:
        r = json.loads(line)
        pg, pcolors = pattern(r)
        matched = []
        for idx, t in enumerate(targets):
            root_ok = ((r["arch"] == "" or r["arch"] == t.arch)
                       and (r["fabric"] != "required" or t.efa)
                       and r["mem_mib"] <= t.mem_mb)
            eligible = [
                (r["vendor"] in ("", "mixed") or g["vendor"] == r["vendor"])
                and (r["floor"] == "" or at_least(g["cap"], r["floor"]))
                for g in t.gpus
            ]
            n_gpu = sum(g["size"] for ok, g in zip(eligible, t.gpus) if ok)
            feasible = (root_ok and r["cores"] <= t.threads
                        and r["gpus"] <= n_gpu)
            if not feasible and root_ok:
                # cardinality shortfall: the one case VF2 cannot decide
                # in reasonable time (factorial backtracking) — decided
                # by the label-count precheck instead.
                continue
            got = t.graph.subisomorphic_vf2(
                pg, color1=t.colors(r, root_ok, eligible), color2=pcolors)
            if got != feasible:
                print(json.dumps(
                    {"err": f"vf2 disagrees with precheck on instance {idx}"}),
                    file=out, flush=True)
                break
            if got:
                matched.append(idx)
        else:
            print(json.dumps({"matched": matched}), file=out, flush=True)


if __name__ == "__main__":
    main()
