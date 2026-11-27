#!/usr/bin/env python3
"""The whole ecosystem match as one relational join: DuckDB batch mode.

Reads a `matchbox export` file (instances + template floors/signatures)
and computes every (template, instance) match in a single query — how a
database engineer would phrase the batch problem, against matchbox's
compiled batch path. Two formulations are timed:

  naive:  templates JOIN instances on the match predicates, with the
          gpu eligibility sum as a correlated aggregate.
  staged: gpu-eligible sums precomputed once per distinct (vendor,
          floor) pair that occurs in demand, then a plain join — the
          reasonable hand optimization.

Prints wall time and total matched pairs for each; the pair count must
equal `matchbox match` output exactly.

Run: python3 baselines/duckdb_join.py export.json
"""
import json
import sys
import time

import duckdb

ATLEAST = """(CASE WHEN g.cap LIKE 'gfx%' OR {f} LIKE 'gfx%'
             THEN g.cap = {f}
             ELSE TRY_CAST(g.cap AS DOUBLE) >= TRY_CAST({f} AS DOUBLE) END)"""

SCALAR = """t.cores <= i.threads AND t.mem_mib <= i.mem_mb
  AND (t.arch = '' OR t.arch = i.arch)
  AND (t.fabric <> 'required' OR i.efa)"""

NAIVE = f"""
SELECT COUNT(*) FROM templates t JOIN inst i
  ON {SCALAR}
  AND t.gpus <= COALESCE((
        SELECT SUM(g.size) FROM gpus g
        WHERE g.idx = i.idx
          AND (t.vendor = '' OR t.vendor = 'mixed' OR g.vendor = t.vendor)
          AND (t.floor = '' OR {ATLEAST.format(f='t.floor')})), 0)
"""

STAGED = f"""
WITH combos AS (
  SELECT DISTINCT vendor, floor FROM templates WHERE gpus > 0
), sums AS (
  SELECT c.vendor, c.floor, g.idx, SUM(g.size) AS n
  FROM combos c JOIN gpus g
    ON (c.vendor = '' OR c.vendor = 'mixed' OR g.vendor = c.vendor)
   AND (c.floor = '' OR {ATLEAST.format(f='c.floor')})
  GROUP BY ALL
)
SELECT COUNT(*) FROM templates t JOIN inst i ON {SCALAR}
LEFT JOIN sums s
  ON s.vendor = t.vendor AND s.floor = t.floor AND s.idx = i.idx
WHERE t.gpus <= COALESCE(s.n, 0)
"""


def main():
    with open(sys.argv[1]) as f:
        data = json.load(f)
    con = duckdb.connect()
    con.execute("CREATE TABLE inst(idx INT, arch TEXT, efa BOOLEAN,"
                " threads INT, mem_mb BIGINT)")
    con.execute("CREATE TABLE gpus(idx INT, vendor TEXT, cap TEXT, size INT)")
    # cores/gpus are BIGINT: jobscripts occasionally ask for absurd
    # counts (1e15 cores) and the floors preserve them faithfully.
    con.execute("CREATE TABLE templates(tid TEXT, cores BIGINT, gpus BIGINT,"
                " mem_mib BIGINT, arch TEXT, fabric TEXT, vendor TEXT,"
                " floor TEXT)")
    inst_rows, gpu_rows = [], []
    for i, inst in enumerate(data["instances"]):
        inst_rows.append(
            (i, inst["arch"], inst["efa"], inst["threads"], inst["mem_mb"]))
        for g in inst["gpus"]:
            gpu_rows.append((i, g["vendor"], g["cap"], g["size"]))
    con.executemany("INSERT INTO inst VALUES (?,?,?,?,?)", inst_rows)
    con.executemany("INSERT INTO gpus VALUES (?,?,?,?)", gpu_rows)
    con.executemany(
        "INSERT INTO templates VALUES (?,?,?,?,?,?,?,?)",
        [(t["id"], t["cores"], t["gpus"], t["mem_mib"], t["arch"],
          t["fabric"], t["vendor"], t["floor"]) for t in data["templates"]])
    print(f"{len(inst_rows)} instances, {len(gpu_rows)} gpu children, "
          f"{len(data['templates'])} templates")

    for name, sql in [("naive", NAIVE), ("staged", STAGED)]:
        t0 = time.perf_counter()
        n = con.execute(sql).fetchone()[0]
        dt = time.perf_counter() - t0
        print(f"  {name:8s} {dt:8.3f}s  matched pairs {n}")


if __name__ == "__main__":
    main()
