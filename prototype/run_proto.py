"""All prototype runs and the matching simulations.  Usage: go build -o node . && python run_proto.py OUT_FOLDER [LARGEST_SEED]   (about 105 minutes on two cores)
runs.jsonl holds one line per run: settings, summary, and the time and group of every final mini-block."""
import json, os, sys, time
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import proto
from cases import *
J = []
def add(tag, name, S, mode, fn=None, reps=3, simkw=None, **k):
    for s in range(1, reps + 1):
        c = base(S, mode, s, Dur=80 if mode == "audited" else 60, **k); J.append((tag, name, fn(c) if fn else c, simkw))
for name, S in (("A", A), ("B", B), ("C", C)):
    for m in ("strict", "certified", "audited"): add("free", name, S, m, simkw={})
for m in ("strict", "certified"): add("silent", "B", B, m, silent, simkw=dict(Silent=.2))
add("group leader stops", "B", B, "certified", lambda c: crash(c, [0], 25), simkw=dict(LFail=1, LFailAt=25., LTime=4., Horizon=60))
add("global leader stops", "B", B, "certified", lambda c: crash(c, [6], 25), simkw=dict(GLFail=True, LFailAt=25., LTime=4., Horizon=60))
for m in ("strict", "certified", "audited"): add("two blocks, votes split", "B", B, m, lambda c: equiv(c, 3), reps=5)
for m in ("certified", "audited"): add("unsafe group", "B", B, m, corrupt)
for m in ("certified", "audited"): add("global leader leaves out a group", "B", B, m, starve)
# 100 processes need a slower link, because the processors of one machine are otherwise fully used
for m in ("strict", "certified", "audited"): add("free", "D slow", D, m, simkw={}, BW=1e6, LTime=2 * LT[m], Timeout=4.0)
J = [(t, n, {**c, "Dur": 120 if n == "D slow" else 160} if n == "D slow" or ("split" in t or "unsafe" in t or "leaves out" in t) and c["Mode"] == "audited" else c, k) for t, n, c, k in J]
def gap(o, g, t):
    """longest pause of a group (or of all groups, g None) that ends after time t"""
    T = [x for x, y in zip(o["ft"], o["gs"]) if g is None or y == g]; return max([b - a for a, b in zip(T, T[1:]) if b > t] or [0])
if __name__ == "__main__":
    out = sys.argv[1]; J = [j for j in J if len(sys.argv) < 3 or j[2]["Seed"] <= int(sys.argv[2]) or "leaves out" in j[0]]; J.sort(key=lambda j: "leaves out" not in j[0]); os.makedirs(out, exist_ok=True); f = open(out + "/runs.jsonl", "a"); t0 = time.time()
    done = {(r["tag"], r["name"], r["Mode"], r["Seed"]) for r in map(json.loads, open(out + "/runs.jsonl"))}
    for n, (tag, name, c, kw) in enumerate(J):
        if (tag, name, c["Mode"], c["Seed"]) in done: continue
        c, L = proto.run(c); o = proto.analyse(c, L); r = dict(tag=tag, name=name, **{k: c[k] for k in ("N", "G", "K", "KG", "Mode", "Seed", "Dur", "LTime", "BW", "Txs", "Pipe")}, nbyz=len(c["Byz"]))
        if "stops" in tag: r["gap"] = gap(o, 0 if "group" in tag else None, 25)
        if "leaves out" in tag: r["gap"] = gap(o, 0, 1); r["gapRest"] = max(gap(o, g, 1) for g in range(1, c["G"]))
        if kw is not None: r["sim"] = proto.sim(c, o["minis"] / c["G"], 3, **kw)
        r.update({k: v if k not in ("ft",) else [round(x, 3) for x in v] for k, v in o.items()}); f.write(json.dumps(r) + "\n"); f.flush()
        print(n + 1, "of", len(J), tag, name, c["Mode"], c["Seed"], "tps %.0f" % o.get("tps", 0), "sim %.0f" % r.get("sim", {}).get("tps", 0), "lat %.2f" % o.get("lat", 0), "sim %.2f" % r.get("sim", {}).get("lat", 0),
              "cpu %.2f" % o["cpu"], "conflicts", o["conflicts"], "views", o["views"], "twins", o["twins"], "rebased", o["rebased"], round(time.time() - t0), "s", flush=True)
    print("done")
