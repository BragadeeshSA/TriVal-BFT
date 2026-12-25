"""Piece 2. load: delay against load, 2,000 validators, 20% faulty bound, open loop as in run_scale.py.
beta: full speed against the faulty share that the groups are sized for; live: the same with that share really silent.
The rows for beta = 0.30 in results/faulty_share_summary.csv come from run_beta30.py (same run length and seeds as the other columns).
Usage: go build -o sim . && python run_load_beta.py OUT.csv      (needs results/network_size_summary.csv)"""
import json, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pandas as pd
from run_fixes import B, HERE
from sizing import fit, small, third, EPS
from run_scale import conf
M = ("hotstuff", "single", "certified", "strict", "audited")
S = pd.read_csv(os.path.join(HERE, "results", "network_size_summary.csv")).set_index(["mode", "N"])
J = []
for m in M:
    for q in (.25, .5, .7, .8, .9, .95):
        for s in range(3): J.append(("load", m, .2, q, {**conf(m, 2000), "Rate": float(S.tps[m, 2000]) * q, "MinB": 1000, "Horizon": 40, "Blocks": 100000, "Seed": 1000 + s}))
def bc(m, N, b):
    if m == "single": return {**B, "Proto": "edr", "N": N, "K": small(N, int(b * N + 1e-9), EPS, third, 3), "Blocks": 100 if b < .3 else 40}
    G, l, g = fit(N, b, m)
    if not G: return None
    c = {**B, "N": N, "G": G, "K": l, "KG": g, "Audit": m == "audited", "LQ": "third" if m == "strict" else "half", "Retry": 1.0 if m == "audited" else .2, "Blocks": 60}
    return {**c, "G": min(G, 6), "ATree": True, "Blocks": 120 if b == .3 else 250} if m == "audited" else c
for N in (500, 1000, 2000):
    for b in (.1, .15, .2, .25, .3):
        for m in M[1:]:
            c = bc(m, N, b)
            if c is None: print("no safe plan:", m, N, b, flush=True); continue
            r = 2 if b == .3 else 3
            for s in range(r): J.append(("beta", m, b, 0, {**c, "Seed": 1000 + s}))
            if N == 2000 and m != "single" and b in (.1, .2, .25):
                for s in range(2): J.append(("live", m, b, 0, {**c, "Silent": b, "Seed": 1000 + s}))
def one(j):
    t = time.time(); c = j[4]
    r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(c), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(err=r.stderr[:300]); o["series"] = json.dumps(o.get("series", ""))
    return dict(tag=j[0], mode=j[1], beta=j[2], load=j[3], **{k: c.get(k, 0) for k in ("N", "G", "K", "KG", "Silent", "Blocks", "Rate", "Horizon", "Seed")}, secs=round(time.time() - t), **o)
if __name__ == "__main__":
    t = time.time(); D = []; print(len(J), "runs", flush=True)
    if len(sys.argv) > 2:
        for j in J:
            if j[0] != "load" and j[4]["Seed"] == 1000: print(j[0], j[1], j[2], {k: j[4].get(k) for k in ("N", "G", "K", "KG")})
        sys.exit()
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for o in ex.map(one, J):
            D.append(o); pd.DataFrame(D).to_csv(sys.argv[1] + ".part", index=False)
            print(o["tag"], o["mode"], o["N"], o["beta"], o["load"], o["Seed"], o["secs"], "s; total", round(time.time() - t), flush=True)
    os.replace(sys.argv[1] + ".part", sys.argv[1]); print("done", len(D), round(time.time() - t), "s")
