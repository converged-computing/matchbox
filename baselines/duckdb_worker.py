#!/usr/bin/env python3
"""The match relation as relational queries: a DuckDB baseline worker.

Speaks the matchbox extern protocol on stdin/stdout (JSONL): first line
is the instance set, loaded into two tables; every following line is one
request, answered with one parameterized query. This file implements the
match semantics independently of the Go code, from the same definition:

  matched(request, instance) iff
    arch unpinned or equal,
    fabric not required or instance has EFA,
    core floor  <= instance hardware threads,
    memory floor <= instance memory,
    gpu floor   <= sum of gpu children passing the request's vendor and
                   capability-floor filters (gfx must match exactly; sm
                   capabilities satisfy any lower floor).
"""
import json
import sys

import duckdb

QUERY = """
SELECT idx FROM inst
WHERE threads >= $1 AND mem_mb >= $2
  AND ($3 = '' OR arch = $3)
  AND ($4 <> 'required' OR efa)
  AND $5 <= COALESCE((
        SELECT SUM(g.size) FROM gpus g
        WHERE g.idx = inst.idx
          AND ($6 = '' OR $6 = 'mixed' OR g.vendor = $6)
          AND ($7 = '' OR (CASE WHEN g.cap LIKE 'gfx%' OR $7 LIKE 'gfx%'
               THEN g.cap = $7
               ELSE TRY_CAST(g.cap AS DOUBLE) >= TRY_CAST($7 AS DOUBLE)
               END))), 0)
ORDER BY idx
"""


def main():
    out = sys.stdout
    init = json.loads(sys.stdin.readline())
    con = duckdb.connect()
    con.execute(
        "CREATE TABLE inst(idx INT, arch TEXT, efa BOOLEAN,"
        " threads INT, mem_mb BIGINT)")
    con.execute("CREATE TABLE gpus(idx INT, vendor TEXT, cap TEXT, size INT)")
    inst_rows, gpu_rows = [], []
    for i, inst in enumerate(init["instances"]):
        inst_rows.append(
            (i, inst["arch"], inst["efa"], inst["threads"], inst["mem_mb"]))
        for g in inst["gpus"]:
            gpu_rows.append((i, g["vendor"], g["cap"], g["size"]))
    con.executemany("INSERT INTO inst VALUES (?,?,?,?,?)", inst_rows)
    if gpu_rows:
        con.executemany("INSERT INTO gpus VALUES (?,?,?,?)", gpu_rows)
    print(json.dumps({"ok": True}), file=out, flush=True)

    for line in sys.stdin:
        r = json.loads(line)
        rows = con.execute(QUERY, [
            r["cores"], r["mem_mib"], r["arch"], r["fabric"],
            r["gpus"], r["vendor"], r["floor"],
        ]).fetchall()
        print(json.dumps({"matched": [x[0] for x in rows]}),
              file=out, flush=True)


if __name__ == "__main__":
    main()
