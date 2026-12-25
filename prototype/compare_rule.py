"""Compares the repeated runs (with the rule against leaving out a group) with the first runs of the same seed.  Usage: python compare_rule.py"""
import json, os
D = os.path.dirname(os.path.abspath(__file__)); L = lambda f: [json.loads(x) for x in open(os.path.join(D, f))]
k = lambda r: (r["tag"], r["name"], r["Mode"], r["Seed"]); old = {}
for r in L("results/runs.jsonl"): old.setdefault(k(r)[:3], []).append(r)
for r in L("results/repeated_with_new_rule.jsonl"):
    if k(r)[:3] not in old: continue
    v = old[k(r)[:3]]; a = [x["tps"] for x in v]; b = [x["lat"] for x in v]; o = next(x for x in v if x["Seed"] == r["Seed"])
    print(*k(r), "| tps %.0f same seed %.0f (%+.1f%%) first runs %.0f-%.0f | delay %.2f, first %.2f-%.2f | conflicts %d views %d (first %s) twins %s" % (r["tps"], o["tps"], 100 * (r["tps"] / o["tps"] - 1), min(a), max(a), r["lat"], min(b), max(b), r["conflicts"], r["views"], [x["views"] for x in v], r["twins"]), "rejected", r["rejected"], "per", r["per"])
