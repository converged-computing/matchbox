#!/usr/bin/env python3
"""Measure why VF2 needs a counting precheck.

A pair whose only defect is a cardinality shortfall in ONE label class —
the request wants one more core than the instance has, while the
instance has plenty of other vertices — makes VF2 enumerate orderings of
interchangeable core vertices before concluding "no". Every ordering
fails the same way, so refusal time is factorial in the target's core
count: measured growth factor is m itself (x9 at m=9, x10 at m=10; 34 s
to refuse m=10 on this machine).

Note the pattern must not be larger than the whole target: VF2
implementations do check total vertex count upfront, which is why the
shortfall has to sit inside one label class to trigger the blowup —
exactly the shape of a real "not enough cores, but lots of memory
vertices" pair.

Run: python3 baselines/vf2_blowup.py
"""
import time

import igraph as ig


def star(n_core, n_other=0):
    n = 1 + n_core + n_other
    g = ig.Graph(n, [(0, v) for v in range(1, n)])
    colors = [0] + [1] * n_core + [2] * n_other
    return g, colors


def main():
    print("pattern wants m+1 cores; target has m cores + 200 other leaves")
    print("target cores  VF2 refusal time   growth")
    prev = None
    for m in range(7, 13):
        tg, tc = star(m, 200)
        pg, pc = star(m + 1)
        t0 = time.perf_counter()
        assert not tg.subisomorphic_vf2(pg, color1=tc, color2=pc)
        dt = time.perf_counter() - t0
        growth = f"x{dt / prev:.1f}" if prev else ""
        print(f"{m:12d}  {dt * 1000:14.2f}ms   {growth}")
        prev = dt
        if dt > 30:
            break
    print("\nfactorial growth: a real instance has up to ~900 hardware")
    print("threads; the label-count precheck decides the same pair in O(1).")


if __name__ == "__main__":
    main()
