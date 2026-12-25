"""Summary tables of the prototype runs.  Usage: python summary.py [results/runs.jsonl]"""
import json, sys, os, collections as C
R = [json.loads(x) for x in open(sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(os.path.abspath(__file__)), "results/runs.jsonl"))]
g = C.defaultdict(list)
for r in R: g[r["tag"], r["name"], r["Mode"]].append(r)
for (tag, name, mode), v in g.items():
    m = lambda f: sum(f(r) for r in v) / len(v); s = "sim" in v[0]
    print(f"{tag} | {name} | {mode} | runs {len(v)} | tps {m(lambda r: r['tps']):.1f} (runs {min(r['tps'] for r in v):.0f} to {max(r['tps'] for r in v):.0f}) | delay {m(lambda r: r['lat']):.2f}", end="")
    if s: a, b = m(lambda r: r["sim"]["tps"]), m(lambda r: r["sim"]["lat"]); print(f" | simulator {a:.1f}, {b:.2f} | differences {100 * (m(lambda r: r['tps']) / a - 1):+.1f}%, {100 * (m(lambda r: r['lat']) / b - 1):+.1f}%", end="")
    if "leaves out" in tag: print(" | pause of the left-out group", [round(r["gap"], 1) for r in v], "longest of the others", [round(r["gapRest"], 1) for r in v], "final per group", [r["per"] for r in v], end="")
    elif "gap" in v[0]: print(" | pause", [round(r["gap"], 1) for r in v], "simulator", [round(r["sim"]["gapHit" if "group" in tag else "gapRest"], 1) for r in v], end="")
    if v[0].get("attacked") and "split" in tag: print(" | attacked groups with two certified blocks", sum(r["split"] for r in v), "| members that switched", sum(r["rebased"] for r in v), "| final blocks per attacked group", [r["per"][:3] for r in v], end="")
    if "unsafe" in tag: print(" | invalid block rejected", [r["rejected"] for r in v], "| final per group", [r["per"] for r in v], "learner rejects", [r["learnbad"] for r in v], end="")
    print(f" | conflicts {sum(r['conflicts'] for r in v)} | processor cores used {m(lambda r: r['cpu']):.2f} (max {max(r['cpu'] for r in v):.2f}) | views {max(r['views'] for r in v)}")
print("runs", len(R), "| final blocks compared at local members", sum(r["checked"] for r in R), "| conflicts", sum(r["conflicts"] for r in R))
