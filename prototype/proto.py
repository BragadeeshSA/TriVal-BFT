"""Runs the prototype (one process per validator) and the simulator with the same settings, and compares them.
Library for run_proto.py."""
import json, os, random, shutil, subprocess, sys, time
from collections import defaultdict
HERE = os.path.dirname(os.path.abspath(__file__)); SIM = os.path.join(HERE, "..", "sim", "sim")
BASE = dict(BW=2e6, Delay=.05, Jit=.1, Fan=4, Txs=100, TxB=500, Pipe=4, GPipe=4, Win=24, Trig=.75, AckT=.05, LTime=4.0, Timeout=2.0, Retry=.2, Dur=60, Seed=1)
PORT = [20000]
def groups(c):
    """the draw is made in the program; its first process prints nothing, so it is repeated here through the logs"""
def run(c, tmp="/tmp/proto"):
    c = {**BASE, **c}
    if c["Mode"] == "audited": c.setdefault("_r", 1); c["Retry"] = c.get("Retry", 1.0)
    d = tmp; shutil.rmtree(d, ignore_errors=True); os.makedirs(d)
    PORT[0] = 20000 + (PORT[0] - 20000 + 200) % 10000
    c.update(Port=PORT[0], Dir=d, T0=int((time.time() + 3 + c["N"] * .02) * 1e9)); c.setdefault("Byz", {})
    json.dump({k: v for k, v in c.items() if k[0] != "_"}, open(d + "/conf.json", "w"))
    P = [subprocess.Popen([HERE + "/node", d + "/conf.json", str(i)], stderr=open(f"{d}/{i}.err", "w"), env={**os.environ, "GOMAXPROCS": "2"}) for i in range(c["N"])]
    rc = [p.wait() for p in P]
    if any(rc): raise RuntimeError([open(f"{d}/{i}.err").read()[:1500] for i in range(c["N"]) if rc[i]][0])
    L = {i: [json.loads(x) for x in open(f"{d}/{i}.log")] for i in range(c["N"])}
    return c, L
def perm(c):
    r = subprocess.run([HERE + "/node", "-perm", str(c["Seed"]), str(c["N"])], capture_output=True, text=True); return json.loads(r.stdout)
def layout(c):
    p = perm({**BASE, **c}); K, G = c["K"], c["G"]
    return [p[g * K:(g + 1) * K] for g in range(G)] + [p[G * K:G * K + c["KG"]]], p[G * K + c["KG"]:]
def analyse(c, L):
    grp, rest = layout(c); h = (c["KG"] - 1) // 3; byz = {int(k) for k in c["Byz"]}
    hon = [i for i in grp[-1] if i not in byz]
    # agreement: all honest global members hold the same sequence, and local members the same final blocks
    seq = {i: {x["k"]: x["d"] for x in L[i] if x["e"] == "large"} for i in hon}; conflicts = 0; ref = {}
    for s in seq.values():
        for k, d in s.items(): conflicts += ref.setdefault(k, d) != d
    fin = {}; where = {}
    for i in hon:
        for x in L[i]:
            if x["e"] == "large":
                for r in x["refs"]: conflicts += fin.setdefault((r["G"], r["H"]), r["D"]) != r["D"]
    checked = 0
    for g in range(c["G"]):
        for i in grp[g]:
            if i not in byz:
                for x in L[i]:
                    if x["e"] == "fin": checked += 1; conflicts += fin.setdefault((g, x["h"]), x["d"]) != x["d"]
    # time at which h+1 global members have decided, in order
    T = defaultdict(list); R = {}
    for i in hon:
        for x in L[i]:
            if x["e"] == "large": T[x["k"]].append(x["t"]); R[x["k"]] = x["refs"]
    ft, lat, gs, hi, k = [], [], [], 0, 1
    while len(T.get(k, [])) >= h + 1:
        hi = max(hi, sorted(T[k])[h])
        for r in R[k]: ft.append(hi); lat.append(hi - r["TS"]); gs.append(r["G"])
        k += 1
    n = len(ft); w = n // 4; E = [L[i][-1] for i in range(c["N"])]
    o = dict(minis=n, larges=k - 1, conflicts=conflicts, checked=checked, cpu=sum(e["cpu"] for e in E) / c["Dur"], lag=max(e["lagms"] for e in E), fetches=sum(e["fetches"] for e in E),
             rebased=sum(e["rebased"] for e in E if e["byz"] != "collude"), views=max([x["v"] for i in range(c["N"]) for x in L[i] if x["e"] == "view"] or [0]),
             twins=len({(x["g"], x["h"]) for i in hon for x in L[i] if x["e"] == "twin"}), rejected=len({(x["g"], x["h"]) for i in hon for x in L[i] if x["e"] == "rejected"}),
             MB=sum(e["sentMB"] for e in E) / max(n, 1), learnbad=sum(x["e"] == "learn" and not x["ok"] for i in rest for x in L[i]), per=[gs.count(g) for g in range(c["G"])], ft=ft, gs=gs)
    dec = defaultdict(set)
    for g in range(c["G"]):
        for i in grp[g]:
            if i not in byz:
                for x in L[i]:
                    if x["e"] == "dec": dec[g].add(x["d"])
    o["attacked"], o["split"] = len(dec), sum(len(v) > 1 for v in dec.values())  # groups attacked; groups whose honest members certified different blocks
    if w: o.update(tps=(n - w) * c["Txs"] / (ft[-1] - ft[w - 1]), lat=sum(lat[w:]) / (n - w) + c["Delay"])
    return o
def sim(c, blocks, seeds=3, **kw):
    c = {**BASE, **c}; out = []
    for s in range(seeds):
        q = dict(Proto="hier", N=c["N"], G=c["G"], K=c["K"], KG=c["KG"], Audit=c["Mode"] == "audited", LQ="third" if c["Mode"] == "strict" else "half", BW=c["BW"], Delay=c["Delay"], Jit=c["Jit"], Fan=c["Fan"],
                 Cores=4, Ver=45e-6, Sign=23e-6, Pair=1.02e-3, BlsSign=.46e-3, Timeout=c["Timeout"], Trig=c["Trig"], LeafOnly=True, Hash=7.6e-10, Avail=True, ATree=c["Mode"] == "audited", Pipe=c["Pipe"], GPipe=c["GPipe"],
                 Win=c["Win"], Txs=c["Txs"], TxB=c["TxB"], Blocks=max(4, round(blocks)), AckT=c["AckT"], Reorder=True, Retry=c["Retry"], Seed=1000 + s, **kw)
        r = subprocess.run([SIM], input=json.dumps(q), capture_output=True, text=True); out.append(json.loads(r.stdout))
    return {k: sum(x[k] for x in out) / len(out) for k in ("tps", "lat", "localLat", "MBPerBlock", "gapHit", "gapRest") if k in out[0]}
