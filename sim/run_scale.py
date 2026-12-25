"""Throughput and delay against network size, five systems, 20% faulty bound, eight blocks in flight.
Stage 1: full speed. Stage 2: half of the mean full-speed rate of the same system and size (open loop, batches of 1,000 to 2,000).
Usage: go build -o sim . && python run_scale.py OUT.csv"""
import json, os, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pandas as pd
from run_fixes import B, HERE, cfg
from sizing import small, third, EPS
NS = (500, 1000, 2000, 5000, 10000)
def conf(m, N):
    if m == "hotstuff": return {**B, "Proto": "hotstuff", "N": N, "K": 0}
    if m == "single": return {**B, "Proto": "edr", "N": N, "K": small(N, int(.2 * N), EPS, third, 3)}
    c = {**B, **cfg(m, N)}
    if m == "audited": return {**c, "G": 6, "ATree": True, "Blocks": 250}
    if m == "strict": return {**c, "Blocks": 60 if N < 10000 else 40}
    return {**c, "Blocks": 100 if N <= 2000 else 60}
def reps(m, N): return 2 if N == 10000 and m in ("strict", "certified", "audited") else 3
def one(j):
    stage, m, c = j; t = time.time()
    r = subprocess.run([os.path.join(HERE, "sim")], input=json.dumps(c), capture_output=True, text=True)
    o = json.loads(r.stdout) if r.returncode == 0 else dict(err=r.stderr[:300])
    o["series"] = json.dumps(o.get("series", ""))
    return dict(stage=stage, mode=m, **{k: c.get(k, 0) for k in ("N", "G", "K", "KG", "Blocks", "Rate", "Horizon", "Seed")}, secs=round(time.time() - t), **o)
def go(J, D, out, t):
    with ThreadPoolExecutor(os.cpu_count()) as ex:
        for o in ex.map(one, J):
            D.append(o); pd.DataFrame(D).to_csv(out + ".part", index=False)
            print(o["stage"], o["mode"], o["N"], o["Seed"], o["secs"], "s; total", round(time.time() - t), flush=True)
if __name__ == "__main__":
    t = time.time(); D = []; M = ("hotstuff", "single", "certified", "strict", "audited")
    go([("full", m, {**conf(m, N), "Seed": 1000 + s}) for N in NS for m in M for s in range(reps(m, N))], D, sys.argv[1], t)
    X = pd.DataFrame(D).groupby(["mode", "N"]).tps.mean()
    go([("half", m, {**conf(m, N), "Rate": float(X[m, N]) / 2, "MinB": 1000, "Horizon": 24, "Blocks": 100000, "Seed": 1000 + s})
        for N in NS for m in M for s in range(reps(m, N))], D, sys.argv[1], t)
    os.replace(sys.argv[1] + ".part", sys.argv[1]); print("done", len(D), round(time.time() - t), "s")
